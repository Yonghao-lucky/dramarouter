package requestrecord

import (
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const redactKeepChars = 8

// 完全匹配的敏感头（小写）。
var sensitiveHeaderNames = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"x-api-key":           true,
	"x-goog-api-key":      true,
	"api-key":             true,
	"apikey":              true,
	"x-auth-token":        true,
	"cookie":              true,
	"set-cookie":          true,
}

// 敏感查询参数（小写）。
var sensitiveQueryKeys = map[string]bool{
	"key": true, "api_key": true, "api-key": true, "apikey": true,
	"x-api-key": true, "x-goog-api-key": true, "access_token": true,
	"refresh_token": true, "id_token": true, "token": true, "secret": true,
	"signature": true, "sig": true,
}

func isSensitiveHeader(name string) bool {
	lower := strings.ToLower(name)
	if sensitiveHeaderNames[lower] {
		return true
	}
	for _, suffix := range sensitiveHeaderSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

// 以这些后缀结尾的头一律视为敏感（例如 Ocp-Apim-Subscription-Key、X-Amz-Security-Token）。
var sensitiveHeaderSuffixes = []string{
	"-key", "-token", "-secret", "-signature", "-credential", "-password", "authorization",
}

// 敏感查询参数按后缀判断，覆盖 key / api_key / x-amz-signature / access_token 等写法。
var sensitiveQuerySuffixes = []string{
	"key", "token", "secret", "signature", "password", "passwd", "credential", "auth", "authorization",
}

func isSensitiveQueryKey(key string) bool {
	lower := strings.ToLower(key)
	if sensitiveQueryKeys[lower] {
		return true
	}
	for _, suffix := range sensitiveQuerySuffixes {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

// maskSecret 只保留前 8 位用于核对是哪把密钥。
// 过短的值（不足 12 位）整体遮蔽，避免短密钥被几乎完整地泄露。
func maskSecret(value string) string {
	scheme := ""
	rest := value
	if len(value) > 7 && strings.EqualFold(value[:7], "bearer ") {
		scheme, rest = value[:7], value[7:]
	}
	if len(rest) < 12 {
		return scheme + "***"
	}
	return scheme + rest[:redactKeepChars] + "***(len " + strconv.Itoa(len(rest)) + ")"
}

// snapshotHeaders 拷贝请求头；redact 为 true 时对敏感头脱敏。
//
// 请求头来自客户，不可信：单个值最多保留 maxHeaderValueBytes，整体最多保留 maxHeadersTotalBytes，
// 超出的头只记录名字与「已省略」，避免构造超大请求头来放大内存和磁盘占用。
func snapshotHeaders(header http.Header, redact bool) map[string][]string {
	result := make(map[string][]string, len(header))
	var total, omitted int
	// 按名字排序后处理：超出总量上限时被省略的头必须是确定的，而不是取决于 map 遍历的随机顺序。
	names := make([]string, 0, len(header))
	for name := range header {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		values := header[name]
		sensitive := redact && isSensitiveHeader(name)
		copied := make([]string, 0, len(values))
		for _, value := range values {
			switch {
			case sensitive:
				value = maskSecret(value)
			case len(value) > maxHeaderValueBytes:
				value = value[:maxHeaderValueBytes] + "…(truncated)"
			}
			total += len(name) + len(value)
			copied = append(copied, value)
		}
		if total > maxHeadersTotalBytes {
			// 超出总量上限后不再保存任何头条目（名字也不存），只计数，避免靠大量不同的头名放大记录。
			omitted++
			continue
		}
		result[name] = copied
	}
	if omitted > 0 {
		result[omittedHeadersKey] = []string{strconv.Itoa(omitted) + " header(s) omitted: header size limit"}
	}
	return result
}

// omittedHeadersKey 是被省略头的计数提示所用的键。
const omittedHeadersKey = "X-Request-Record-Omitted"

const (
	maxHeaderValueBytes  = 8 << 10
	maxHeadersTotalBytes = 128 << 10
)

var urlInTextPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

// redactErrorText 对错误文本里出现的 URL 查询串脱敏。
// Go 的传输层错误会带完整 URL（例如 baidu 渠道的 ?access_token=...），而 URL 字段本身已脱敏，
// 错误文本不处理的话密钥会从这里漏出去。
func redactErrorText(text string, redact bool) string {
	if !redact || !strings.Contains(text, "://") {
		return text
	}
	return urlInTextPattern.ReplaceAllStringFunc(text, func(match string) string {
		return redactURL(match, true)
	})
}

// redactQuery 对查询串中的敏感参数脱敏；解析失败时原样返回。
func redactQuery(rawQuery string, redact bool) string {
	if !redact || rawQuery == "" {
		return rawQuery
	}
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return rawQuery
	}
	changed := false
	for key, items := range values {
		if !isSensitiveQueryKey(key) {
			continue
		}
		for i, item := range items {
			items[i] = maskSecret(item)
		}
		changed = true
	}
	if !changed {
		return rawQuery
	}
	return values.Encode()
}

// redactURL 对完整 URL 的查询串脱敏。
func redactURL(rawURL string, redact bool) string {
	if !redact {
		return rawURL
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.RawQuery == "" {
		return rawURL
	}
	parsed.RawQuery = redactQuery(parsed.RawQuery, true)
	return parsed.String()
}
