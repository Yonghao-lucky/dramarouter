package requestrecord

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/request_record_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() { gin.SetMode(gin.TestMode) }

func fixedRequestID(c *gin.Context) {
	c.Set(common.RequestIdKey, idNov27Hour10)
	c.Next()
}

// newTestManager 把全局 manager 指到临时目录，并在测试结束后恢复。
func newTestManager(t *testing.T) *manager {
	t.Helper()
	budget.used.Store(0)
	m := getManager()
	prevStore, prevQueue := m.store, m.queue
	m.store = newStore(t.TempDir())
	m.queue = make(chan *Record, 16)
	m.lastFreeAt = time.Time{}
	// 未鉴权限速与暂停状态是进程级的，必须按用例重置，否则同一秒内的用例会互相耗尽额度。
	m.anonMu.Lock()
	m.anonWindow, m.anonCount = 0, 0
	m.anonMu.Unlock()
	m.capReached.Store(false)
	m.setPaused("")
	t.Cleanup(func() { m.store, m.queue = prevStore, prevQueue })
	return m
}

func setSettings(t *testing.T, mutate func(s *request_record_setting.RequestRecordSetting)) {
	t.Helper()
	original := request_record_setting.Get()
	cfg := original
	cfg.Enabled = true
	cfg.MinFreeDiskGB = 0
	mutate(&cfg)
	request_record_setting.Set(cfg)
	// 恢复修改前的完整配置，避免用例之间互相污染。
	t.Cleanup(func() { request_record_setting.Set(original) })
}

// drain 取出一条排队中的记录。生产路径里预算由 persist 归还；
// 测试直接读队列，所以在这里补上同样的归还，避免预算在用例之间泄漏。
func drain(m *manager) *Record {
	select {
	case record := <-m.queue:
		m.releaseQueued(record)
		return record
	case <-time.After(2 * time.Second):
		return nil
	}
}

func TestMiddlewareDisabledRecordsNothing(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) { s.Enabled = false })

	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	router.POST("/v1/chat/completions", func(c *gin.Context) { c.String(200, "ok") })
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}")))

	assert.Equal(t, "ok", recorder.Body.String())
	assert.Nil(t, drain(m), "a disabled recorder must not enqueue anything")
	assert.EqualValues(t, 0, budget.Used())
}

func TestMiddlewareRecordsAuthFailureWithHeaders(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})

	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	router.POST("/v1/messages", func(c *gin.Context) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "invalid token"}})
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/messages?beta=true", strings.NewReader(`{"model":"x"}`))
	req.Header.Set("Authorization", "Bearer sk-TESTAAAAbcdefghijklmnopqrstuvwxyz0123456789ABCDE")
	req.Header.Set("Anthropic-Version", "2023-06-01")
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	require.Equal(t, http.StatusUnauthorized, recorder.Code)

	record := drain(m)
	require.NotNil(t, record, "requests rejected before relay (401) must still be recorded: header problems are exactly what this feature is for")
	assert.Equal(t, idNov27Hour10, record.Overview.RequestID)
	assert.Equal(t, 401, record.Overview.Status)
	assert.Equal(t, "/v1/messages", record.Overview.Path)
	assert.Equal(t, "beta=true", record.ClientRequest.Query)
	assert.Equal(t, []string{"2023-06-01"}, record.ClientRequest.Headers["Anthropic-Version"])
	assert.Equal(t, []string{"Bearer sk-TESTA***(len 51)"}, record.ClientRequest.Headers["Authorization"])
	assert.NotContains(t, mustJSON(t, record), "bcdefghijklmnopqrstuvwxyz0123456789ABCDE", "the full key must never reach the stored record")
	assert.Equal(t, "not_read", record.ClientRequest.Body.Skipped, "the middleware never reads the body itself; before relay it is simply unread")
	assert.NotNil(t, record.UpstreamAttempts, "no upstream round trip must still serialize as [] rather than null, or the viewer breaks on exactly the requests that need it")
	assert.Contains(t, mustJSON(t, record), `"upstream_attempts":[]`)
	assert.Contains(t, record.ClientResponse.Body.Text, "invalid token")
	assert.True(t, record.Redacted)
	assert.EqualValues(t, 0, budget.Used(), "all memory budget returned once the record is built")
}

func TestMiddlewareRecordsBodyOnceRelayCachedIt(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})

	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		_, err := common.GetBodyStorage(c)
		require.NoError(t, err)
		c.JSON(200, gin.H{"id": "chatcmpl-1"})
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"kimi-k3.1-pro","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)

	record := drain(m)
	require.NotNil(t, record)
	assert.JSONEq(t, `{"model":"kimi-k3.1-pro","messages":[]}`, record.ClientRequest.Body.Text)
	assert.False(t, record.ClientRequest.Body.Truncated)
}

func TestMiddlewareSkipsNonPostAndWebsocket(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})
	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	router.GET("/v1/models", func(c *gin.Context) { c.String(200, "[]") })
	router.POST("/v1/realtime", func(c *gin.Context) { c.String(200, "ws") })

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	ws := httptest.NewRequest(http.MethodPost, "/v1/realtime", nil)
	ws.Header.Set("Upgrade", "websocket")
	router.ServeHTTP(httptest.NewRecorder(), ws)

	assert.Nil(t, drain(m), "model-list polling and websocket upgrades are noise and are not recorded")
}

func TestMiddlewareStreamRecordsClientAndUpstreamSeparately(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Msh-Usage-Cache-Write-Tokens-1h", "8704")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hel\"}}]}\n\n")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\n")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		body, _ := io.ReadAll(c.Request.Body)
		out, _ := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions?key=AIzaSyD-0123456789abcdefghijklmnop", bytes.NewReader(body))
		out.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
		out.Header.Set("Authorization", "Bearer sk-upstream-secret-0123456789abcdef")
		out.Header.Set("Content-Type", "application/json")
		handle := BeginUpstream(c, out)
		resp, err := http.DefaultClient.Do(out)
		require.NoError(t, err)
		handle.WrapResponse(resp)
		defer resp.Body.Close()

		c.Header("Content-Type", "text/event-stream")
		c.Status(200)
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		_, _ = c.Writer.Write(data)
		SetStreamEnd(c, "done", nil)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"stream":true}`))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)

	record := drain(m)
	require.NotNil(t, record)
	require.Len(t, record.UpstreamAttempts, 1)
	attempt := record.UpstreamAttempts[0]

	assert.Equal(t, 200, attempt.Status)
	assert.Equal(t, []string{"8704"}, attempt.ResponseHeaders["Msh-Usage-Cache-Write-Tokens-1h"], "upstream response headers (cache headers) are kept")
	assert.Contains(t, attempt.ResponseBody.Text, "data: [DONE]", "raw upstream SSE text is kept for comparison with what the client received")
	assert.JSONEq(t, `{"stream":true}`, attempt.RequestBody.Text)
	assert.NotContains(t, attempt.URL, "0123456789abcdef", "secrets in the upstream URL are masked")
	assert.NotContains(t, mustJSON(t, attempt.RequestHeaders), "upstream-secret-0123456789abcdef", "the channel key is the supplier's credential and is masked too")
	require.NotNil(t, attempt.Stream)
	assert.True(t, attempt.Stream.SawTerminator)
	assert.Equal(t, 3, attempt.Stream.ChunkCount)

	require.NotNil(t, record.Stream)
	assert.True(t, record.Overview.IsStream)
	assert.Equal(t, "done", record.Stream.EndReason)
	assert.True(t, record.Stream.SawTerminator)
	assert.Equal(t, 3, record.Stream.ChunkCount)
	assert.Contains(t, record.ClientResponse.Body.Text, "data: [DONE]")
	assert.EqualValues(t, len(recorder.Body.Bytes()), record.ClientResponse.WrittenBytes)
	assert.EqualValues(t, 0, budget.Used())
}

func TestStreamCutOffWithoutTerminatorIsVisible(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})
	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	router.POST("/v1/messages", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Status(200)
		_, _ = c.Writer.WriteString("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"par\"}}\n\n")
		SetStreamEnd(c, "scanner_error", io.ErrUnexpectedEOF)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{}`))
	router.ServeHTTP(httptest.NewRecorder(), req)

	record := drain(m)
	require.NotNil(t, record)
	require.NotNil(t, record.Stream)
	assert.False(t, record.Stream.SawTerminator, "no message_stop seen: this is the truncation signal")
	assert.Equal(t, "scanner_error", record.Stream.EndReason)
	assert.Contains(t, record.Stream.EndError, "unexpected EOF")
}

func TestUpstreamTransportFailureIsRecorded(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})
	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		out, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:1/unreachable", strings.NewReader("{}"))
		handle := BeginUpstream(c, out)
		_, err := http.DefaultClient.Do(out)
		require.Error(t, err)
		handle.Failed(err)
		c.JSON(502, gin.H{"error": "upstream unavailable"})
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}")))

	record := drain(m)
	require.NotNil(t, record)
	require.Len(t, record.UpstreamAttempts, 1)
	assert.Equal(t, 0, record.UpstreamAttempts[0].Status, "status 0 means no upstream response was received")
	assert.NotEmpty(t, record.UpstreamAttempts[0].Error)
}

func TestRetriesProduceOneAttemptEach(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(429)
			_, _ = io.WriteString(w, `{"error":"This model is at capacity"}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		for i := 0; i < 2; i++ {
			out, _ := http.NewRequest(http.MethodPost, upstream.URL, strings.NewReader("{}"))
			handle := BeginUpstream(c, out)
			resp, err := http.DefaultClient.Do(out)
			require.NoError(t, err)
			handle.WrapResponse(resp)
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		c.JSON(200, gin.H{"ok": true})
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}")))

	record := drain(m)
	require.NotNil(t, record)
	require.Len(t, record.UpstreamAttempts, 2)
	assert.Equal(t, 1, record.UpstreamAttempts[0].Attempt)
	assert.Equal(t, 429, record.UpstreamAttempts[0].Status)
	assert.Contains(t, record.UpstreamAttempts[0].ResponseBody.Text, "at capacity", "error bodies are kept")
	assert.Equal(t, 2, record.UpstreamAttempts[1].Attempt)
	assert.Equal(t, 200, record.UpstreamAttempts[1].Status)
	assert.Equal(t, 1, record.Overview.RetryCount)
}

func TestResponseBodyRecordingCanBeDisabledButErrorsAreStillKept(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) { s.RecordResponseBody = false })
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("fail") == "1" {
			w.WriteHeader(500)
			_, _ = io.WriteString(w, `{"error":"boom"}`)
			return
		}
		_, _ = io.WriteString(w, `{"secret_completion":"private answer"}`)
	}))
	defer upstream.Close()

	run := func(failing string) *Record {
		router := gin.New()
		router.Use(fixedRequestID, Middleware())
		router.POST("/x", func(c *gin.Context) {
			out, _ := http.NewRequest(http.MethodPost, upstream.URL+"?fail="+failing, strings.NewReader("{}"))
			handle := BeginUpstream(c, out)
			resp, _ := http.DefaultClient.Do(out)
			handle.WrapResponse(resp)
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			c.String(resp.StatusCode, "x")
		})
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}")))
		return drain(m)
	}

	ok := run("0")
	require.NotNil(t, ok)
	assert.NotContains(t, mustJSON(t, ok), "private answer", "with response recording off, a successful completion is not stored")
	assert.Equal(t, "disabled", ok.UpstreamAttempts[0].ResponseBody.Skipped)

	failed := run("1")
	require.NotNil(t, failed)
	assert.Contains(t, failed.UpstreamAttempts[0].ResponseBody.Text, "boom", "error responses are always kept")
}

func TestOversizedResponseKeepsHeadAndTail(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) { s.MaxBodyMB = 1 })
	big := strings.Repeat("a", 3<<20) + "THE-VERY-END"
	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	router.POST("/x", func(c *gin.Context) {
		c.Header("Content-Type", "text/plain")
		_, _ = c.Writer.WriteString(big)
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}")))

	record := drain(m)
	require.NotNil(t, record)
	body := record.ClientResponse.Body
	assert.True(t, body.Truncated)
	assert.True(t, strings.HasSuffix(body.Tail, "THE-VERY-END"), "the end of a long response is what truncation bugs need")
	assert.EqualValues(t, len(big), body.Size)
	assert.True(t, record.Overview.AnyBodyTruncated)
	assert.Less(t, len(body.Text)+len(body.Tail), 1<<20+16)
}

func TestMemoryBudgetExhaustionNeverBreaksTheRequest(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) { s.MemoryBudgetMB = 64 })
	hog := budget.used.Add(64<<20 - 10)
	t.Cleanup(func() { budget.used.Add(-(64<<20 - 10)) })
	require.Greater(t, hog, int64(0))

	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	payload := strings.Repeat("z", 1<<20)
	router.POST("/x", func(c *gin.Context) { c.String(200, payload) })
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}")))

	assert.Equal(t, 200, recorder.Code)
	assert.Equal(t, payload, recorder.Body.String(), "the client still receives the complete response")
	// 预算被占满：正文不会被复制，记录本身也因排队预算不足被丢弃并计数，
	// 两种情况下都不能影响请求。
	assert.Nil(t, drain(m), "with no budget left even the small record is dropped rather than queued")
	assert.GreaterOrEqual(t, m.store.dropped.Load(), int64(1))
}

// 预算还有余量但不够复制大正文时：记录保留，正文标注 memory_budget。
func TestPartialBudgetSkipsBodyButKeepsRecord(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) { s.MemoryBudgetMB = 64 })
	hog := int64(64<<20 - 100<<10)
	budget.used.Add(hog)
	t.Cleanup(func() { budget.used.Add(-hog) })

	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	router.POST("/x", func(c *gin.Context) { c.String(200, strings.Repeat("z", 1<<20)) })
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}")))

	record := drain(m)
	require.NotNil(t, record)
	assert.Equal(t, "memory_budget", record.ClientResponse.Body.Skipped)
	assert.EqualValues(t, 1<<20, record.ClientResponse.WrittenBytes)
}

func TestFullQueueDropsInsteadOfBlocking(t *testing.T) {
	m := newTestManager(t)
	m.queue = make(chan *Record, 1)
	m.enqueue(&Record{})
	done := make(chan struct{})
	go func() {
		m.enqueue(&Record{})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("enqueue blocked on a full queue; this would stall client requests")
	}
	assert.EqualValues(t, 1, m.store.dropped.Load())
}

func TestWriterPersistsRecordReadableByID(t *testing.T) {
	m := newTestManager(t)
	record := &Record{Version: SchemaVersion, Overview: Overview{RequestID: idNov27Hour10, Status: 200}}
	m.persist(record)

	raw, err := Read(idNov27Hour10)
	require.NoError(t, err)
	var got Record
	require.NoError(t, common.Unmarshal(raw, &got))
	assert.Equal(t, idNov27Hour10, got.Overview.RequestID)
	assert.EqualValues(t, 1, m.store.written.Load())

	file := filepath.Join(m.store.root, "20261127", "10", idNov27Hour10+".json.gz")
	f, err := os.Open(file)
	require.NoError(t, err)
	defer f.Close()
	_, err = gzip.NewReader(f)
	assert.NoError(t, err, "files on disk are gzip-compressed")
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := common.Marshal(v)
	require.NoError(t, err)
	return string(data)
}

// 记录器只能旁路观察：开启与关闭记录时，客户收到的字节必须完全一致，
// 流式响应的转发也不能因为复制而改变分片内容。
func TestRecordingDoesNotChangeWhatTheClientReceives(t *testing.T) {
	m := newTestManager(t)
	body := "data: {\"a\":1}\n\ndata: {\"a\":2}\n\ndata: [DONE]\n\n"
	serve := func(enabled bool) string {
		setSettings(t, func(s *request_record_setting.RequestRecordSetting) { s.Enabled = enabled })
		router := gin.New()
		router.Use(fixedRequestID, Middleware())
		router.POST("/x", func(c *gin.Context) {
			c.Header("Content-Type", "text/event-stream")
			c.Header("X-Custom", "kept")
			c.Status(http.StatusAccepted)
			for _, part := range strings.SplitAfter(body, "\n\n") {
				_, _ = c.Writer.WriteString(part)
				c.Writer.Flush()
			}
		})
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}")))
		assert.Equal(t, http.StatusAccepted, recorder.Code)
		assert.Equal(t, "kept", recorder.Header().Get("X-Custom"))
		return recorder.Body.String()
	}
	off, on := serve(false), serve(true)
	assert.Equal(t, body, off)
	assert.Equal(t, off, on, "enabling the recorder must not alter a single byte sent to the client")
	assert.NotNil(t, drain(m))
}

// handler panic 也必须归还内存预算，否则预算会随 panic 慢慢泄漏直到所有记录都被跳过。
func TestPanicInHandlerStillReleasesBudget(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})
	router := gin.New()
	router.Use(gin.Recovery(), fixedRequestID, Middleware())
	router.POST("/x", func(c *gin.Context) {
		_, _ = c.Writer.WriteString("partial")
		panic("boom")
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}")))
	record := drain(m)
	assert.EqualValues(t, 0, budget.Used(), "buffers and the queued record both return their budget even though the handler panicked")
	require.NotNil(t, record, "a request that panicked mid-response is exactly the kind worth having a record of")
	assert.Contains(t, record.ClientResponse.Body.Text, "partial")
}

// 请求 ID 不是网关生成的格式时不能落盘，避免用客户可控的值拼路径。
func TestInvalidRequestIDIsNotRecorded(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(common.RequestIdKey, "../../etc/passwd"); c.Next() }, Middleware())
	router.POST("/x", func(c *gin.Context) { c.String(200, "ok") })
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}")))
	assert.Nil(t, drain(m))
	assert.EqualValues(t, 0, budget.Used())
}

func TestDiskGuardPausesAndResumesWrites(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) { s.MinFreeDiskGB = 2048 })
	if _, _, ok := diskSpace(m.store.root); !ok {
		t.Skip("disk space is not available on this platform")
	}
	require.NoError(t, os.MkdirAll(m.store.root, 0o750))
	assert.False(t, m.writesAllowed(), "less free space than the minimum must pause writes")
	assert.True(t, m.store.paused.Load())

	router := gin.New()
	router.Use(fixedRequestID, Middleware())
	router.POST("/x", func(c *gin.Context) { c.String(200, "ok") })
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}")))
	assert.Equal(t, "ok", recorder.Body.String(), "a paused recorder never affects the request")
	assert.Nil(t, drain(m))
	assert.GreaterOrEqual(t, m.store.dropped.Load(), int64(1))

	setSettings(t, func(s *request_record_setting.RequestRecordSetting) { s.MinFreeDiskGB = 0 })
	assert.True(t, m.writesAllowed())
	assert.False(t, m.store.paused.Load())
}

// 迟到的写入（释放后仍有人往缓冲区写）不能再占用预算，否则这部分预算永远还不回去。
func TestWriteAfterReleaseDoesNotReserveBudget(t *testing.T) {
	budget.used.Store(0)
	buffer := newHeadTailBuffer(1024, 1<<20)
	_, _ = buffer.Write([]byte("before"))
	_ = bodyFromBuffer(buffer, "text/plain")
	require.EqualValues(t, 0, budget.Used())

	n, err := buffer.Write([]byte("late write after the snapshot"))
	require.NoError(t, err)
	assert.Equal(t, 29, n, "the relay's read must still see a normal successful write")
	assert.EqualValues(t, 0, budget.Used(), "a late write must not take budget it will never give back")
}

// 排队等待写盘的记录也要占预算：磁盘变慢时队列不能无限占用内存。
func TestQueuedRecordsCountTowardsMemoryBudget(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) { s.MemoryBudgetMB = 64 })
	m.queue = make(chan *Record, 100)
	big := &Record{ClientResponse: ClientResponse{Body: Body{Text: strings.Repeat("x", 20<<20)}}}

	for i := 0; i < 5; i++ {
		m.enqueue(&Record{ClientResponse: big.ClientResponse})
	}
	assert.EqualValues(t, 3, len(m.queue), "only as many 20MB records as fit in a 64MB budget may wait in the queue")
	assert.EqualValues(t, 2, m.store.dropped.Load(), "the rest are dropped, never blocked")
	assert.LessOrEqual(t, budget.Used(), int64(64<<20))

	for len(m.queue) > 0 {
		m.persist(<-m.queue)
	}
	assert.EqualValues(t, 0, budget.Used(), "budget is returned once the records are written")
}

func TestQueueFullReturnsBudget(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})
	m.queue = make(chan *Record, 1)
	m.enqueue(&Record{})
	m.enqueue(&Record{})
	assert.EqualValues(t, 1, m.store.dropped.Load())
	_ = drain(m)
	assert.EqualValues(t, 0, budget.Used(), "a record dropped because the queue was full must not keep its budget")
}

// finish 组装过程中如果 panic，只丢这一条，并把已占用的预算还回去。
func TestFinishPanicReleasesBudget(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})
	rec := newRecorder(request_record_setting.Get())
	attempt := &attemptRecorder{started: time.Now(), body: rec.newBuffer()}
	_, _ = attempt.body.Write([]byte(strings.Repeat("a", 4096)))
	rec.attempts = []*attemptRecorder{attempt}
	require.Greater(t, budget.Used(), int64(0))

	router := gin.New()
	router.Use(fixedRequestID, func(c *gin.Context) {
		tap := &responseTap{ResponseWriter: c.Writer, rec: rec, buffer: rec.newBuffer()}
		c.Writer = tap
		c.Request = nil // 让 finish 内部访问 c.Request 时 panic
		finish(c, rec, tap)
	})
	router.POST("/x", func(c *gin.Context) {})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}")))

	assert.EqualValues(t, 0, budget.Used(), "a panic while building the record must not leak the reserved budget")
	assert.Nil(t, drain(m))
}

// 未鉴权请求任何人都能构造：必须限速，不能把写盘队列占满、挤掉合法请求的记录。
func TestAnonymousFloodIsRateLimitedAndAuthenticatedStillRecorded(t *testing.T) {
	m := newTestManager(t)
	setSettings(t, func(s *request_record_setting.RequestRecordSetting) {})
	m.queue = make(chan *Record, 1000)

	serve := func(authenticated bool) {
		router := gin.New()
		router.Use(fixedRequestID, Middleware(), func(c *gin.Context) {
			if authenticated {
				c.Set("token_id", 7)
			}
			c.Next()
		})
		router.POST("/x", func(c *gin.Context) { c.String(http.StatusUnauthorized, "no") })
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}")))
	}
	for i := 0; i < 200; i++ {
		serve(false)
	}
	anonymous := len(m.queue)
	assert.LessOrEqual(t, anonymous, 2*anonymousRecordsPerSecond, "a flood of unauthenticated requests records at most a few per second")
	assert.Greater(t, anonymous, 0, "but some samples are still kept, enough to debug a client's bad headers")

	for i := 0; i < 50; i++ {
		serve(true)
	}
	assert.Equal(t, anonymous+50, len(m.queue), "authenticated requests are never throttled by the anonymous limit")
	assert.GreaterOrEqual(t, m.store.dropped.Load(), int64(200-2*anonymousRecordsPerSecond))
}

func TestRedactionCoversVendorSpecificSecrets(t *testing.T) {
	header := http.Header{}
	header.Set("Ocp-Apim-Subscription-Key", "0123456789abcdef0123456789abcdef")
	header.Set("X-Amz-Security-Token", "FwoGZXIvYXdzEJr0123456789abcdef")
	header.Set("X-Custom-Signature", "abcdef0123456789abcdef0123")
	redacted := mustJSON(t, snapshotHeaders(header, true))
	for _, secret := range []string{"0123456789abcdef0123456789abcdef", "FwoGZXIvYXdzEJr0123456789abcdef", "abcdef0123456789abcdef0123"} {
		assert.NotContains(t, redacted, secret)
	}
	query := redactQuery("X-Amz-Signature=abcdef0123456789abcdef0123&X-Amz-Credential=AKIA0123456789ABCDEF&password=hunter2hunter2&model=x", true)
	assert.NotContains(t, query, "abcdef0123456789abcdef0123")
	assert.NotContains(t, query, "AKIA0123456789ABCDEF")
	assert.NotContains(t, query, "hunter2hunter2")
	assert.Contains(t, query, "model=x", "non-sensitive parameters stay readable")
}

func TestTransportErrorTextDoesNotLeakURLSecrets(t *testing.T) {
	text := `Post "https://aip.baidubce.com/rpc/2.0/ai_custom/v1?access_token=24.0123456789abcdef0123456789abcdef.123": dial tcp: lookup failed`
	masked := redactErrorText(text, true)
	assert.NotContains(t, masked, "0123456789abcdef0123456789abcdef")
	assert.Contains(t, masked, "dial tcp: lookup failed", "the actual failure reason stays readable")
	assert.Equal(t, text, redactErrorText(text, false))
}

func TestOversizedHeadersAreBounded(t *testing.T) {
	header := http.Header{}
	header.Set("X-Big", strings.Repeat("a", 1<<20))
	for i := 0; i < 400; i++ {
		header.Set("X-Filler-"+strings.Repeat("n", i%50)+string(rune('a'+i%26))+string(rune('a'+(i/26)%26)), strings.Repeat("b", 6<<10))
	}
	out := snapshotHeaders(header, true)
	var total int
	for k, v := range out {
		for _, value := range v {
			total += len(k) + len(value)
		}
	}
	assert.LessOrEqual(t, total, maxHeadersTotalBytes+2*maxHeaderValueBytes, "a client cannot inflate the stored record with huge headers")
	assert.NotEmpty(t, out[omittedHeadersKey], "the record says that headers were omitted instead of silently dropping them")
	require.NotEmpty(t, out["X-Big"], "ordering is deterministic, so the same headers survive every time")
	assert.LessOrEqual(t, len(out["X-Big"][0]), maxHeaderValueBytes+64)
}
