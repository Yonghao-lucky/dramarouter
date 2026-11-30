// Package requestrecord 把经过网关的请求、上游往返和响应存成磁盘上的压缩 JSON 文件，
// 文件名即 request_id，供 root 按 ID 排查问题。
//
// 设计约束：
//   - 默认关闭，由 setting/request_record_setting 控制；
//   - 记录失败、队列满、磁盘不足一律只丢记录，绝不影响正常请求；
//   - 不写数据库，路径由 request_id 直接推算，不需要索引。
package requestrecord

// SchemaVersion 是单条记录 JSON 的结构版本，前端据此兼容。
const SchemaVersion = 1

// Body 是一段被记录的正文。超出单个正文上限时保留首尾，并标注被省略的字节数。
type Body struct {
	// Text 是正文文本；二进制内容不存，只留 ContentType 与 Size。
	// 被截断时 Text 只是开头部分，结尾部分在 Tail。
	Text string `json:"text,omitempty"`
	// Tail 仅在 Truncated 时有值：正文的结尾部分。排查截断问题时，结尾比开头更关键。
	Tail string `json:"tail,omitempty"`
	// ContentType 是该正文的 Content-Type（若已知）。
	ContentType string `json:"content_type,omitempty"`
	// Size 是原始正文字节数。
	Size int64 `json:"size"`
	// Truncated 为 true 表示 Text 只含首尾两段，中间被省略。
	Truncated bool `json:"truncated,omitempty"`
	// OmittedBytes 是被省略的字节数。
	OmittedBytes int64 `json:"omitted_bytes,omitempty"`
	// Binary 为 true 表示内容为二进制（图片、音频等），未保存。
	Binary bool `json:"binary,omitempty"`
	// Skipped 说明未保存的原因：memory_budget / disabled / multipart。
	Skipped string `json:"skipped,omitempty"`
}

// Overview 是记录的概览，前端首屏展示。
type Overview struct {
	RequestID string `json:"request_id"`
	Node      string `json:"node"`
	// StartedAt / FinishedAt 为 Unix 毫秒。
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at"`
	DurationMs int64  `json:"duration_ms"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	ClientIP   string `json:"client_ip"`
	UserID     int    `json:"user_id,omitempty"`
	TokenID    int    `json:"token_id,omitempty"`
	TokenName  string `json:"token_name,omitempty"`
	Model      string `json:"model,omitempty"`
	Group      string `json:"group,omitempty"`
	// Status 是最终返回给客户的 HTTP 状态码。
	Status   int  `json:"status"`
	IsStream bool `json:"is_stream"`
	// RetryCount 是除首次外的重试次数，等于 len(UpstreamAttempts)-1（至少为 0）。
	RetryCount int `json:"retry_count"`
	// Truncated 记录项被整体丢弃的情形不会出现在这里；该字段表示
	// 本条记录里有任意正文被截断，便于前端提示。
	AnyBodyTruncated bool `json:"any_body_truncated,omitempty"`
}

// ClientRequest 是客户发给网关的原始请求。
type ClientRequest struct {
	Headers map[string][]string `json:"headers"`
	// Query 是 URL 查询串（已按设置对 key 等敏感参数脱敏）。
	Query string `json:"query,omitempty"`
	Body  Body   `json:"body"`
}

// UpstreamAttempt 是网关向上游发出的一次请求及其响应。重试会产生多份。
type UpstreamAttempt struct {
	Attempt     int    `json:"attempt"`
	ChannelID   int    `json:"channel_id"`
	ChannelName string `json:"channel_name,omitempty"`
	ChannelType int    `json:"channel_type,omitempty"`
	// URL 是上游地址（查询串中的 key 已脱敏）。
	URL            string              `json:"url"`
	Method         string              `json:"method"`
	StartedAt      int64               `json:"started_at"`
	FirstByteMs    int64               `json:"first_byte_ms,omitempty"`
	DurationMs     int64               `json:"duration_ms"`
	RequestHeaders map[string][]string `json:"request_headers"`
	RequestBody    Body                `json:"request_body"`
	// Status 为 0 表示没有收到上游响应（连接失败、超时等），此时看 Error。
	Status          int                 `json:"status"`
	Proto           string              `json:"proto,omitempty"`
	ResponseHeaders map[string][]string `json:"response_headers,omitempty"`
	// ResponseBody 是上游原始响应正文（流式为原始 SSE 文本）。
	ResponseBody Body `json:"response_body"`
	// Error 是请求上游时的传输层错误（没有响应时才有）。
	Error string `json:"error,omitempty"`
	// Stream 仅在上游返回 SSE 时有值：网关从上游收到的分片统计，
	// 与顶层 Stream（返回给客户的分片）对照，可判断截断发生在上游还是网关转换环节。
	Stream *Stream `json:"stream,omitempty"`
}

// Stream 描述流式响应的结束方式，用于判断截断责任方。
type Stream struct {
	// EndReason 取自网关内部的 StreamEndReason：done / eof / timeout / client_gone /
	// scanner_error / handler_stop / panic / ping_fail。
	EndReason string `json:"end_reason"`
	EndError  string `json:"end_error,omitempty"`
	// SawTerminator 表示是否看到了协议的正常结束标记
	// （[DONE]、message_stop、response.completed 等）。
	SawTerminator bool  `json:"saw_terminator"`
	ChunkCount    int   `json:"chunk_count"`
	FirstChunkMs  int64 `json:"first_chunk_ms,omitempty"`
	LastChunkMs   int64 `json:"last_chunk_ms,omitempty"`
	// ClientDisconnected 表示客户端在响应完成前先断开了连接。
	ClientDisconnected bool `json:"client_disconnected,omitempty"`
}

// ClientResponse 是网关返回给客户的响应。
type ClientResponse struct {
	Status  int                 `json:"status"`
	Headers map[string][]string `json:"headers"`
	Body    Body                `json:"body"`
	// WrittenBytes 是实际写给客户的字节数（含流式分片），与 Body.Size 对照可判断是否被截断。
	WrittenBytes int64 `json:"written_bytes"`
}

// Record 是一条完整记录，对应磁盘上的一个 <request_id>.json.gz 文件。
type Record struct {
	Version          int               `json:"version"`
	Overview         Overview          `json:"overview"`
	ClientRequest    ClientRequest     `json:"client_request"`
	UpstreamAttempts []UpstreamAttempt `json:"upstream_attempts"`
	Stream           *Stream           `json:"stream,omitempty"`
	ClientResponse   ClientResponse    `json:"client_response"`
	// Redacted 表示写入时请求头是否经过脱敏。
	Redacted bool `json:"redacted"`
	// Notes 记录写入过程中的提示，例如因内存预算跳过了某些正文。
	Notes []string `json:"notes,omitempty"`
}
