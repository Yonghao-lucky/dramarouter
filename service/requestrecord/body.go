package requestrecord

import (
	"bytes"
	"io"
	"mime"
	"strings"
	"unicode/utf8"
)

// buildBody 把原始字节整理成一段可存的正文。
// limit 是单个正文上限；超出时保留开头与结尾各一半，中间标注省略字节数。
// 排查截断问题看的是结尾，所以不能只留开头。
func buildBody(data []byte, size int64, contentType string, limit int) Body {
	body := Body{Size: size, ContentType: contentType}
	if size == 0 && len(data) == 0 {
		return body
	}
	if isBinaryContentType(contentType) || (len(data) > 0 && !looksLikeText(data)) {
		body.Binary = true
		return body
	}
	if limit <= 0 || len(data) <= limit {
		body.Text = toValidText(data)
		if int64(len(data)) < size {
			// 调用方只提供了前缀（例如流式缓冲已满），要如实标注。
			body.Truncated = true
			body.OmittedBytes = size - int64(len(data))
		}
		return body
	}
	half := limit / 2
	head := trimToRuneBoundaryEnd(data[:half])
	tail := trimToRuneBoundaryStart(data[len(data)-half:])
	body.Text = toValidText(head)
	body.Tail = toValidText(tail)
	body.Truncated = true
	body.OmittedBytes = size - int64(len(head)) - int64(len(tail))
	if body.OmittedBytes < 0 {
		body.OmittedBytes = 0
	}
	return body
}

func isBinaryContentType(contentType string) bool {
	if contentType == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(contentType))
	}
	switch {
	case strings.HasPrefix(mediaType, "image/"),
		strings.HasPrefix(mediaType, "audio/"),
		strings.HasPrefix(mediaType, "video/"),
		mediaType == "application/octet-stream",
		mediaType == "application/zip",
		mediaType == "application/pdf":
		return true
	}
	return false
}

// looksLikeText 抽样前 4KB 判断是否为文本：含 NUL 字节或非法 UTF-8 比例过高视为二进制。
func looksLikeText(data []byte) bool {
	sample := data
	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return false
	}
	// 采样边界可能切在多字节字符中间，去掉末尾不完整字符再判断。
	sample = trimToRuneBoundaryEnd(sample)
	invalid := 0
	for len(sample) > 0 {
		r, width := utf8.DecodeRune(sample)
		if r == utf8.RuneError && width == 1 {
			invalid++
		}
		sample = sample[width:]
	}
	return invalid*20 <= len(data[:min(len(data), 4096)])
}

// trimToRuneBoundaryEnd 去掉末尾被切断的多字节字符。
func trimToRuneBoundaryEnd(data []byte) []byte {
	for i := 0; i < utf8.UTFMax && i < len(data); i++ {
		idx := len(data) - 1 - i
		if utf8.RuneStart(data[idx]) {
			if r, width := utf8.DecodeRune(data[idx:]); r == utf8.RuneError && width <= 1 && len(data)-idx < utf8.UTFMax {
				return data[:idx]
			}
			return data
		}
	}
	return data
}

// trimToRuneBoundaryStart 去掉开头被切断的多字节字符残片。
func trimToRuneBoundaryStart(data []byte) []byte {
	for i := 0; i < utf8.UTFMax && i < len(data); i++ {
		if utf8.RuneStart(data[i]) {
			return data[i:]
		}
	}
	return data
}

// toValidText 把字节转成合法 UTF-8 文本，非法字节替换为 U+FFFD。
func toValidText(data []byte) string {
	return strings.ToValidUTF8(string(data), "�")
}

// readHeadTail 从一个可能很大的正文里只读开头与结尾各 half 字节，不把整体读进内存。
// 对支持随机读取的 reader（磁盘缓存是 *os.File）直接定位到结尾；
// 其余 reader 顺序读取，但只保留首尾（内存里的开销由 headTailBuffer 的预算控制）。
func readHeadTail(reader io.Reader, size int64, limit int, newBuffer func() *headTailBuffer) (*headTailBuffer, error) {
	buffer := newBuffer()
	half := int64(limit) / 2
	file, seekable := reader.(io.ReaderAt)
	if !seekable || size <= 0 || size <= int64(limit) {
		_, err := io.Copy(buffer, reader)
		return buffer, err
	}
	head := make([]byte, half)
	n, err := file.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return buffer, err
	}
	_, _ = buffer.Write(head[:n])
	// 中间部分不读，用「已跳过的字节数」告知缓冲区，保证 Size 与 OmittedBytes 仍然准确。
	buffer.skip(size - int64(n) - half)
	tail := make([]byte, half)
	m, err := file.ReadAt(tail, size-half)
	if err != nil && err != io.EOF {
		return buffer, err
	}
	_, _ = buffer.Write(tail[:m])
	return buffer, nil
}
