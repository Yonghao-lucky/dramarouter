package requestrecord

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/request_record_setting"
	"github.com/gin-gonic/gin"
)

// contextKey 把 recorder 挂在 gin.Context 上，供上游埋点取用。
const contextKey = "request_record_recorder"

// recorder 收集一次请求的全部信息，请求结束时组装成 Record 入队。
type recorder struct {
	settings request_record_setting.RequestRecordSetting
	budget   int64
	limit    int
	redact   bool

	started time.Time

	mu       sync.Mutex
	attempts []*attemptRecorder
	finished bool

	clientBody *headTailBuffer
	notes      []string
}

// attemptRecorder 是一次上游请求的记录。
type attemptRecorder struct {
	attempt UpstreamAttempt
	started time.Time
	body    *headTailBuffer
	sampler *streamSampler
	tap     *bodyTap
}

func newRecorder(settings request_record_setting.RequestRecordSetting) *recorder {
	return &recorder{
		settings: settings,
		budget:   int64(settings.MemoryBudgetMB) << 20,
		limit:    settings.MaxBodyMB << 20,
		redact:   settings.RedactHeaders,
		started:  time.Now(),
	}
}

func (r *recorder) newBuffer() *headTailBuffer {
	return newHeadTailBuffer(r.limit, r.budget)
}

func (r *recorder) addNote(note string) {
	r.mu.Lock()
	r.notes = append(r.notes, note)
	r.mu.Unlock()
}

// captureClientBody 取客户请求体的首尾。只使用 relay 已经读入并缓存的请求体，
// 绝不在这里主动读取：本中间件位于鉴权之前，主动读会让未鉴权的大请求先被完整缓冲。
// 未读取（例如鉴权失败）时标注 not_read，此时请求头才是排查重点。
func (r *recorder) captureClientBody(c *gin.Context, contentType string) Body {
	if strings.HasPrefix(strings.ToLower(contentType), "multipart/") {
		return Body{Size: c.Request.ContentLength, ContentType: contentType, Skipped: "multipart"}
	}
	value, ok := c.Get(common.KeyBodyStorage)
	storage, isStorage := value.(common.BodyStorage)
	if !ok || !isStorage || storage == nil {
		return Body{Size: c.Request.ContentLength, ContentType: contentType, Skipped: "not_read"}
	}
	reader, err := storage.NewReader()
	if err != nil {
		return Body{Size: c.Request.ContentLength, ContentType: contentType, Skipped: "not_read"}
	}
	defer reader.Close()
	buffer, err := readHeadTail(reader, storage.Size(), r.limit, r.newBuffer)
	if err != nil {
		buffer.release()
		return Body{Size: c.Request.ContentLength, ContentType: contentType, Skipped: "not_read"}
	}
	return bodyFromBuffer(buffer, contentType)
}

// ---- gin 响应包装：旁路复制写给客户的字节 ----

type responseTap struct {
	gin.ResponseWriter
	rec     *recorder
	buffer  *headTailBuffer
	sampler *streamSampler
	written int64
	// firstWrite / lastWrite 用于判断流式首末分片时间。
	firstWrite time.Time
	lastWrite  time.Time
}

func (w *responseTap) Write(data []byte) (int, error) {
	if w.sampler == nil && w.written == 0 && isStreamResponse(w.ResponseWriter.Header()) {
		w.sampler = newStreamSampler()
	}
	n, err := w.ResponseWriter.Write(data)
	if n > 0 {
		now := time.Now()
		if w.firstWrite.IsZero() {
			w.firstWrite = now
		}
		w.lastWrite = now
		w.written += int64(n)
		if w.buffer != nil {
			_, _ = w.buffer.Write(data[:n])
		}
		if w.sampler != nil {
			w.sampler.feed(data[:n])
		}
	}
	return n, err
}

func (w *responseTap) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

// Unwrap 让 http.ResponseController 能找到底层 Writer（SetWriteDeadline、Flush 等）。
func (w *responseTap) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ---- 上游往返埋点 ----

// BeginUpstream 在向上游发送请求前调用，返回的句柄用于记录响应。未开启时返回 nil，
// 对 nil 句柄调用任何方法都是安全的空操作。
func BeginUpstream(c *gin.Context, req *http.Request) *Upstream {
	rec := recorderFrom(c)
	if rec == nil || req == nil {
		return nil
	}
	attempt := &attemptRecorder{started: time.Now()}
	attempt.attempt = UpstreamAttempt{
		ChannelID:      common.GetContextKeyInt(c, constant.ContextKeyChannelId),
		ChannelName:    common.GetContextKeyString(c, constant.ContextKeyChannelName),
		ChannelType:    common.GetContextKeyInt(c, constant.ContextKeyChannelType),
		URL:            redactURL(req.URL.String(), rec.redact),
		Method:         req.Method,
		StartedAt:      attempt.started.UnixMilli(),
		RequestHeaders: snapshotHeaders(req.Header, rec.redact),
	}
	contentType := req.Header.Get("Content-Type")
	switch {
	case strings.HasPrefix(strings.ToLower(contentType), "multipart/"):
		attempt.attempt.RequestBody = Body{Size: req.ContentLength, ContentType: contentType, Skipped: "multipart"}
	case req.GetBody != nil:
		// GetBody 返回独立游标的副本，流式复制首尾，不会消耗真正要发送的请求体，
		// 也不会把磁盘缓存里的大请求体整体读入内存。
		attempt.attempt.RequestBody = copyRequestBody(rec, req, contentType)
	default:
		attempt.attempt.RequestBody = Body{Size: req.ContentLength, ContentType: contentType, Skipped: "not_read"}
	}
	rec.mu.Lock()
	attempt.attempt.Attempt = len(rec.attempts) + 1
	rec.attempts = append(rec.attempts, attempt)
	rec.mu.Unlock()
	return &Upstream{rec: rec, attempt: attempt}
}

func copyRequestBody(rec *recorder, req *http.Request, contentType string) Body {
	reader, err := req.GetBody()
	if err != nil || reader == nil {
		return Body{Size: req.ContentLength, ContentType: contentType, Skipped: "not_read"}
	}
	defer reader.Close()
	buffer, err := readHeadTail(reader, req.ContentLength, rec.limit, rec.newBuffer)
	if err != nil {
		buffer.release()
		return Body{Size: req.ContentLength, ContentType: contentType, Skipped: "not_read"}
	}
	return bodyFromBuffer(buffer, contentType)
}

// Upstream 是一次上游请求的记录句柄。
type Upstream struct {
	rec     *recorder
	attempt *attemptRecorder
}

// Failed 记录没有拿到上游响应的情形（连接失败、超时等）。
func (u *Upstream) Failed(err error) {
	if u == nil {
		return
	}
	u.attempt.attempt.DurationMs = time.Since(u.attempt.started).Milliseconds()
	if err != nil {
		u.attempt.attempt.Error = truncateString(redactErrorText(err.Error(), u.rec.redact), 2000)
	}
}

// WrapResponse 在收到上游响应后调用：记录状态与响应头，并旁路复制响应正文。
// 返回的 Response.Body 与原来的读取行为完全一致，只是多了一份复制。
func (u *Upstream) WrapResponse(resp *http.Response) {
	if u == nil || resp == nil {
		return
	}
	a := &u.attempt.attempt
	a.Status = resp.StatusCode
	a.Proto = resp.Proto
	a.FirstByteMs = time.Since(u.attempt.started).Milliseconds()
	a.ResponseHeaders = snapshotHeaders(resp.Header, u.rec.redact)
	contentType := resp.Header.Get("Content-Type")
	a.ResponseBody = Body{ContentType: contentType, Skipped: "disabled"}
	if !u.rec.settings.RecordResponseBody && resp.StatusCode < 400 {
		return
	}
	if resp.Body == nil || isBinaryContentType(contentType) {
		a.ResponseBody = Body{ContentType: contentType, Binary: resp.Body != nil}
		return
	}
	u.attempt.body = u.rec.newBuffer()
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		u.attempt.sampler = newStreamSampler()
	}
	tap := &bodyTap{
		ReadCloser: resp.Body,
		buffer:     u.attempt.body,
		sampler:    u.attempt.sampler,
		attempt:    u.attempt,
	}
	u.attempt.tap = tap
	resp.Body = tap
}

type bodyTap struct {
	io.ReadCloser
	buffer  *headTailBuffer
	sampler *streamSampler
	attempt *attemptRecorder
	// mu 保护 closed/readErr，Close 与 Read 可能来自不同协程。
	mu      sync.Mutex
	closed  bool
	readErr error
}

func (t *bodyTap) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	if n > 0 {
		_, _ = t.buffer.Write(p[:n])
		if t.sampler != nil {
			t.sampler.feed(p[:n])
		}
	}
	if err != nil && err != io.EOF {
		t.mu.Lock()
		t.readErr = err
		t.mu.Unlock()
	}
	return n, err
}

func (t *bodyTap) Close() error {
	t.mu.Lock()
	t.closed = true
	t.mu.Unlock()
	return t.ReadCloser.Close()
}

// readError 返回读取上游响应体时遇到的非 EOF 错误（断流的直接证据）。
func (t *bodyTap) readError(redact bool) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.readErr == nil {
		return ""
	}
	return truncateString(redactErrorText(t.readErr.Error(), redact), 500)
}

func recorderFrom(c *gin.Context) *recorder {
	if c == nil {
		return nil
	}
	value, ok := c.Get(contextKey)
	if !ok {
		return nil
	}
	rec, _ := value.(*recorder)
	return rec
}

func truncateString(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "…"
}
