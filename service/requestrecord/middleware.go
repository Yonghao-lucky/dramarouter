package requestrecord

import (
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/request_record_setting"
	"github.com/gin-gonic/gin"
)

// Middleware 记录经过中转路由的请求。功能关闭时每个请求只多一次原子读，不做任何其它事情。
// 必须挂在 RequestId 之后、鉴权之前，这样 401 等鉴权失败的请求也会被记录。
func Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		settings := request_record_setting.Get()
		if !settings.Enabled || !shouldRecordRequest(c.Request) {
			c.Next()
			return
		}
		m := getManager()
		if !m.writesAllowed() {
			m.store.dropped.Add(1)
			c.Next()
			return
		}
		rec := newRecorder(settings)
		c.Set(contextKey, rec)
		tap := &responseTap{ResponseWriter: c.Writer, rec: rec}
		if settings.RecordResponseBody {
			tap.buffer = rec.newBuffer()
		}
		c.Writer = tap

		// 无论 handler 是否 panic，都要在请求结束时产出记录并归还内存预算。
		defer func() {
			finish(c, rec, tap)
		}()
		c.Next()
	}
}

// shouldRecordRequest 过滤掉不值得记录的请求：模型列表轮询、探测用的 GET/HEAD、WebSocket。
func shouldRecordRequest(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return false
	}
	return true
}

// finish 组装并入队一条记录。任何环节出错都只会丢记录，不会向上抛出。
func finish(c *gin.Context, rec *recorder, tap *responseTap) {
	rec.mu.Lock()
	if rec.finished {
		rec.mu.Unlock()
		return
	}
	rec.finished = true
	attempts := append([]*attemptRecorder(nil), rec.attempts...)
	notes := append([]string(nil), rec.notes...)
	rec.mu.Unlock()
	// 组装过程中任何 panic 都只丢这一条记录，并归还已占用的内存预算。
	defer func() {
		if r := recover(); r != nil {
			releaseAll(rec, tap, attempts)
		}
	}()

	finished := time.Now()
	requestID := c.GetString(common.RequestIdKey)
	if !ValidRequestID(requestID) {
		releaseAll(rec, tap, attempts)
		return
	}
	// 没有通过令牌鉴权（鉴权中间件会设置 token_id）的请求任何人都能构造，限速记录。
	if c.GetInt("token_id") == 0 && !getManager().allowAnonymous(finished) {
		releaseAll(rec, tap, attempts)
		getManager().store.dropped.Add(1)
		return
	}
	clientBody := rec.captureClientBody(c, c.Request.Header.Get("Content-Type"))

	record := &Record{
		Version:  SchemaVersion,
		Redacted: rec.redact,
		Overview: Overview{
			RequestID:  requestID,
			Node:       common.NodeName,
			StartedAt:  rec.started.UnixMilli(),
			FinishedAt: finished.UnixMilli(),
			DurationMs: finished.Sub(rec.started).Milliseconds(),
			Method:     c.Request.Method,
			Path:       c.Request.URL.Path,
			ClientIP:   c.ClientIP(),
			UserID:     c.GetInt("id"),
			TokenID:    c.GetInt("token_id"),
			TokenName:  c.GetString("token_name"),
			Model:      common.GetContextKeyString(c, constant.ContextKeyOriginalModel),
			Group:      common.GetContextKeyString(c, constant.ContextKeyUsingGroup),
			Status:     c.Writer.Status(),
			IsStream:   isStreamResponse(tap.Header()),
		},
		ClientRequest: ClientRequest{
			Headers: snapshotHeaders(c.Request.Header, rec.redact),
			Query:   redactQuery(c.Request.URL.RawQuery, rec.redact),
			Body:    clientBody,
		},
		Notes: notes,
		// 始终序列化为数组：鉴权失败等没有任何上游往返的请求，前端按数组遍历，null 会让查看器报错。
		UpstreamAttempts: make([]UpstreamAttempt, 0, len(attempts)),
	}

	for _, attempt := range attempts {
		record.UpstreamAttempts = append(record.UpstreamAttempts, finalizeAttempt(rec, attempt))
	}
	if n := len(record.UpstreamAttempts); n > 1 {
		record.Overview.RetryCount = n - 1
	}

	respContentType := tap.Header().Get("Content-Type")
	record.ClientResponse = ClientResponse{
		Status: tap.Status(), Headers: snapshotHeaders(tap.Header(), rec.redact), WrittenBytes: tap.written,
	}
	if tap.buffer != nil {
		record.ClientResponse.Body = bodyFromBuffer(tap.buffer, respContentType)
	} else {
		record.ClientResponse.Body = Body{Size: tap.written, ContentType: respContentType, Skipped: "disabled"}
	}
	tap.buffer = nil

	if record.Overview.IsStream {
		record.Stream = buildStream(c, rec, tap)
	}
	for _, body := range collectBodies(record) {
		if body.Truncated {
			record.Overview.AnyBodyTruncated = true
		}
		if body.Skipped == "memory_budget" {
			record.Notes = append(record.Notes, "some bodies were skipped because the memory budget was exhausted")
			break
		}
	}
	getManager().enqueue(record)
}

func collectBodies(r *Record) []Body {
	bodies := []Body{r.ClientRequest.Body, r.ClientResponse.Body}
	for _, a := range r.UpstreamAttempts {
		bodies = append(bodies, a.RequestBody, a.ResponseBody)
	}
	return bodies
}

func isStreamResponse(header http.Header) bool {
	return strings.Contains(strings.ToLower(header.Get("Content-Type")), "text/event-stream")
}

// finalizeAttempt 把一次上游往返的缓冲区转成 UpstreamAttempt，并归还内存预算。
func finalizeAttempt(rec *recorder, attempt *attemptRecorder) UpstreamAttempt {
	result := attempt.attempt
	if result.DurationMs == 0 {
		result.DurationMs = time.Since(attempt.started).Milliseconds()
	}
	if attempt.body != nil {
		result.ResponseBody = bodyFromBuffer(attempt.body, result.ResponseBody.ContentType)
		attempt.body = nil
	}
	if attempt.sampler != nil {
		chunks, saw, firstMs, lastMs := attempt.sampler.result(attempt.started)
		result.Stream = &Stream{SawTerminator: saw, ChunkCount: chunks, FirstChunkMs: firstMs, LastChunkMs: lastMs}
		if attempt.tap != nil {
			// 读取上游响应体时遇到的非 EOF 错误，是「上游中途断开」的直接证据。
			result.Stream.EndError = attempt.tap.readError(rec.redact)
			if result.Stream.EndError != "" {
				result.Stream.EndReason = "upstream_read_error"
			}
		}
	}
	return result
}

// buildStream 汇总返回给客户的流式响应信息。
func buildStream(c *gin.Context, rec *recorder, tap *responseTap) *Stream {
	stream := &Stream{}
	if tap.sampler != nil {
		chunks, saw, firstMs, lastMs := tap.sampler.result(rec.started)
		stream.ChunkCount, stream.SawTerminator, stream.FirstChunkMs, stream.LastChunkMs = chunks, saw, firstMs, lastMs
	}
	if info, ok := c.Get("relay_stream_end"); ok {
		if end, ok := info.(StreamEnd); ok {
			stream.EndReason, stream.EndError = end.Reason, end.Error
		}
	}
	if c.Request.Context().Err() != nil {
		stream.ClientDisconnected = true
	}
	return stream
}

// StreamEnd 由流式处理代码在结束时设置到 gin.Context（键 relay_stream_end），
// 把网关内部的结束原因交给记录器。
type StreamEnd struct {
	Reason string
	Error  string
}

// SetStreamEnd 记录流式响应的结束原因；未开启记录时是空操作。
func SetStreamEnd(c *gin.Context, reason string, err error) {
	if recorderFrom(c) == nil {
		return
	}
	end := StreamEnd{Reason: reason}
	if err != nil {
		end.Error = truncateString(redactErrorText(err.Error(), request_record_setting.Get().RedactHeaders), 500)
	}
	c.Set("relay_stream_end", end)
}

// releaseAll 在放弃记录时归还所有已占用的内存预算。
func releaseAll(rec *recorder, tap *responseTap, attempts []*attemptRecorder) {
	if tap.buffer != nil {
		tap.buffer.release()
		tap.buffer = nil
	}
	for _, a := range attempts {
		if a.body != nil {
			a.body.release()
			a.body = nil
		}
	}
}
