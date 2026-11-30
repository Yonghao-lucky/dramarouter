package requestrecord

import (
	"sync"
	"sync/atomic"
)

// memoryBudget 限制「正在记录中的请求」与「等待写盘的记录」占用的内存总量。
// 预算耗尽后，新的正文不再复制，并在记录里标注 skipped=memory_budget，请求本身不受影响。
type memoryBudget struct {
	used atomic.Int64
}

var budget memoryBudget

// reserve 尝试占用 n 字节；超出上限时返回 false 且不占用。
func (b *memoryBudget) reserve(n int64, limit int64) bool {
	if n <= 0 {
		return true
	}
	for {
		current := b.used.Load()
		if current+n > limit {
			return false
		}
		if b.used.CompareAndSwap(current, current+n) {
			return true
		}
	}
}

func (b *memoryBudget) release(n int64) {
	if n > 0 {
		b.used.Add(-n)
	}
}

// Used 返回当前占用的字节数，供状态面板展示。
func (b *memoryBudget) Used() int64 {
	return b.used.Load()
}

// headTailBuffer 边接收数据边保留「开头 + 结尾」，中间超出的部分只计数不保存。
// 排查截断问题看的是结尾，所以不能只留开头。
type headTailBuffer struct {
	mu          sync.Mutex
	headCap     int
	tailCap     int
	budgetLimit int64

	head     []byte
	ring     []byte
	ringPos  int
	total    int64
	reserved int64
	// memorySkipped 为 true 表示因内存预算耗尽而停止复制，之后的数据只计数。
	memorySkipped bool
	// released 为 true 表示快照已取走、预算已归还；之后迟到的写入只计数，
	// 不能再占用预算，否则这部分预算永远不会被归还。
	released bool
}

// newHeadTailBuffer limitBytes 是该正文的保留上限（开头与结尾各占一半）。
func newHeadTailBuffer(limitBytes int, budgetLimit int64) *headTailBuffer {
	if limitBytes < 2 {
		limitBytes = 2
	}
	headCap := limitBytes / 2
	return &headTailBuffer{headCap: headCap, tailCap: limitBytes - headCap, budgetLimit: budgetLimit}
}

// Write 实现 io.Writer；永远不返回错误，以免影响被旁路的真实读写。
func (b *headTailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.total += int64(n)
	if b.memorySkipped || b.released {
		return n, nil
	}
	if len(b.head) < b.headCap && len(p) > 0 {
		take := min(b.headCap-len(b.head), len(p))
		if !b.reserveLocked(int64(take)) {
			return n, nil
		}
		b.head = append(b.head, p[:take]...)
		p = p[take:]
	}
	for len(p) > 0 {
		if len(b.ring) < b.tailCap {
			take := min(b.tailCap-len(b.ring), len(p))
			if !b.reserveLocked(int64(take)) {
				return n, nil
			}
			b.ring = append(b.ring, p[:take]...)
			p = p[take:]
			continue
		}
		take := min(b.tailCap-b.ringPos, len(p))
		copy(b.ring[b.ringPos:], p[:take])
		b.ringPos = (b.ringPos + take) % b.tailCap
		p = p[take:]
	}
	return n, nil
}

func (b *headTailBuffer) reserveLocked(n int64) bool {
	if !budget.reserve(n, b.budgetLimit) {
		b.memorySkipped = true
		return false
	}
	b.reserved += n
	return true
}

// snapshot 返回开头、按时间顺序排列的结尾、总字节数。dropped 表示中间是否有数据被省略。
func (b *headTailBuffer) snapshot() (head []byte, tail []byte, total int64, memorySkipped bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	head = append([]byte(nil), b.head...)
	if len(b.ring) < b.tailCap || b.ringPos == 0 {
		tail = append([]byte(nil), b.ring...)
	} else {
		tail = make([]byte, 0, len(b.ring))
		tail = append(tail, b.ring[b.ringPos:]...)
		tail = append(tail, b.ring[:b.ringPos]...)
	}
	return head, tail, b.total, b.memorySkipped
}

// release 归还占用的预算；快照取走后调用，之后该缓冲区不再使用。
func (b *headTailBuffer) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.released = true
	budget.release(b.reserved)
	b.reserved = 0
	b.head, b.ring = nil, nil
}

// bodyFromBuffer 把缓冲区转成 Body：没有丢弃数据时是完整正文，否则保留首尾。
func bodyFromBuffer(buffer *headTailBuffer, contentType string) Body {
	head, tail, total, memorySkipped := buffer.snapshot()
	buffer.release()
	if memorySkipped && total > int64(len(head)+len(tail)) {
		// 预算耗尽时首尾都不完整，只如实标注，不拿残缺数据冒充正文。
		return Body{Size: total, ContentType: contentType, Skipped: "memory_budget"}
	}
	return bodyFromParts(head, tail, total, contentType)
}

// bodyFromParts 由开头、结尾和总大小构造 Body。
func bodyFromParts(head, tail []byte, total int64, contentType string) Body {
	if int64(len(head)+len(tail)) >= total {
		return buildBody(append(head, tail...), total, contentType, 0)
	}
	body := Body{Size: total, ContentType: contentType}
	if isBinaryContentType(contentType) || (len(head) > 0 && !looksLikeText(head)) {
		body.Binary = true
		return body
	}
	head = trimToRuneBoundaryEnd(head)
	tail = trimToRuneBoundaryStart(tail)
	body.Text = toValidText(head)
	body.Tail = toValidText(tail)
	body.Truncated = true
	body.OmittedBytes = max(total-int64(len(head))-int64(len(tail)), 0)
	return body
}

// recordFootprint 估算一条已组装记录在内存里的大小，用于排队期间的预算占用。
// 只统计正文与请求头的字节数；结构体本身的开销相对正文可以忽略。
func recordFootprint(r *Record) int64 {
	size := int64(len(r.ClientRequest.Body.Text) + len(r.ClientRequest.Body.Tail) + len(r.ClientRequest.Query))
	size += int64(len(r.ClientResponse.Body.Text) + len(r.ClientResponse.Body.Tail))
	size += headersFootprint(r.ClientRequest.Headers) + headersFootprint(r.ClientResponse.Headers)
	for i := range r.UpstreamAttempts {
		a := &r.UpstreamAttempts[i]
		size += int64(len(a.RequestBody.Text) + len(a.RequestBody.Tail) + len(a.ResponseBody.Text) + len(a.ResponseBody.Tail) + len(a.URL) + len(a.Error))
		size += headersFootprint(a.RequestHeaders) + headersFootprint(a.ResponseHeaders)
	}
	return size + 2048
}

func headersFootprint(h map[string][]string) int64 {
	var size int64
	for name, values := range h {
		size += int64(len(name)) + 16
		for _, v := range values {
			size += int64(len(v))
		}
	}
	return size
}

// skip 登记「被调用方主动跳过、从未写入缓冲区」的字节数，使总大小与省略量保持准确。
func (b *headTailBuffer) skip(n int64) {
	if n <= 0 {
		return
	}
	b.mu.Lock()
	b.total += n
	b.mu.Unlock()
}
