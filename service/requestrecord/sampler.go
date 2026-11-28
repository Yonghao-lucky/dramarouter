package requestrecord

import (
	"bytes"
	"sync"
	"time"
)

// maxPartialLine 限制未完成行的缓存，防止异常超长行占用内存。
const maxPartialLine = 64 << 10

var (
	dataPrefix        = []byte("data:")
	doneMarker        = []byte("[DONE]")
	claudeStopMarkers = [][]byte{[]byte(`"type":"message_stop"`), []byte(`"type": "message_stop"`)}
	responsesDone     = [][]byte{
		[]byte(`"type":"response.completed"`), []byte(`"type": "response.completed"`),
		[]byte(`"type":"response.incomplete"`), []byte(`"type": "response.incomplete"`),
		[]byte(`"type":"response.failed"`), []byte(`"type": "response.failed"`),
	}
)

// streamSampler 旁路观察一段 SSE 文本：统计分片数、首末分片时间，并判断是否看到了协议的正常结束标记。
// 它只读取字节流，不修改任何内容，也不会因为解析失败影响转发。
type streamSampler struct {
	mu            sync.Mutex
	partial       []byte
	chunks        int
	sawTerminator bool
	first, last   time.Time
}

func newStreamSampler() *streamSampler { return &streamSampler{} }

func (s *streamSampler) feed(p []byte) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.first.IsZero() {
		s.first = now
	}
	s.last = now
	data := p
	if len(s.partial) > 0 {
		data = append(s.partial, p...)
		s.partial = nil
	}
	for {
		idx := bytes.IndexByte(data, '\n')
		if idx < 0 {
			break
		}
		s.scanLine(bytes.TrimRight(data[:idx], "\r"))
		data = data[idx+1:]
	}
	if len(data) > 0 && len(data) <= maxPartialLine {
		s.partial = append([]byte(nil), data...)
	}
}

func (s *streamSampler) scanLine(line []byte) {
	if bytes.HasPrefix(line, []byte("event:")) {
		name := bytes.TrimSpace(line[len("event:"):])
		if bytes.Equal(name, []byte("message_stop")) || bytes.Equal(name, []byte("response.completed")) {
			s.sawTerminator = true
		}
		return
	}
	if !bytes.HasPrefix(line, dataPrefix) {
		return
	}
	s.chunks++
	payload := bytes.TrimSpace(line[len(dataPrefix):])
	if bytes.Equal(payload, doneMarker) {
		s.sawTerminator = true
		return
	}
	if s.sawTerminator {
		return
	}
	for _, marker := range claudeStopMarkers {
		if bytes.Contains(payload, marker) {
			s.sawTerminator = true
			return
		}
	}
	for _, marker := range responsesDone {
		if bytes.Contains(payload, marker) {
			s.sawTerminator = true
			return
		}
	}
}

// result 汇总采样结果；started 是请求开始时间，用于换算首末分片的相对毫秒。
func (s *streamSampler) result(started time.Time) (chunks int, sawTerminator bool, firstMs, lastMs int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.first.IsZero() {
		firstMs = s.first.Sub(started).Milliseconds()
	}
	if !s.last.IsZero() {
		lastMs = s.last.Sub(started).Milliseconds()
	}
	return s.chunks, s.sawTerminator, firstMs, lastMs
}
