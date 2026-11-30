package requestrecord

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaskSecret(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"bearer long key keeps first 8 of the token", "Bearer sk-TESTAAAAbcdefghijklmnopqrstuvwxyz0123456789ABCDE", "Bearer sk-TESTA***(len 51)"},
		{"bare long key", "sk-TESTBBBBbcdefghijklmnopqrstuvwxyz0123456789ABCDE", "sk-TESTB***(len 51)"},
		{"short secret is fully masked", "abc123", "***"},
		{"bearer with short token is fully masked", "Bearer abc", "Bearer ***"},
		{"empty", "", "***"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, maskSecret(tc.in))
		})
	}
}

func TestSnapshotHeadersRedaction(t *testing.T) {
	header := http.Header{}
	header.Set("Authorization", "Bearer sk-TESTAAAAbcdefghijklmnopqrstuvwxyz0123456789ABCDE")
	header.Set("X-Api-Key", "sk-TESTBBBBbcdefghijklmnopqrstuvwxyz0123456789ABCDE")
	header.Set("X-Goog-Api-Key", "AIzaSyD-0123456789abcdefghijklmnopqrstuv")
	header.Set("Cookie", "session=abcdefghijklmnop1234")
	header.Set("Anthropic-Version", "2023-06-01")
	header.Set("User-Agent", "claude-cli/2.1.3")
	header.Add("Accept", "text/event-stream")
	header.Add("Accept", "application/json")

	redacted := snapshotHeaders(header, true)
	assert.Equal(t, []string{"Bearer sk-TESTA***(len 51)"}, redacted["Authorization"])
	assert.Equal(t, []string{"sk-TESTB***(len 51)"}, redacted["X-Api-Key"])
	assert.NotContains(t, redacted["X-Goog-Api-Key"][0], "0123456789abcdef")
	assert.NotContains(t, redacted["Cookie"][0], "abcdefghijklmnop1234")
	assert.Equal(t, []string{"2023-06-01"}, redacted["Anthropic-Version"], "non-sensitive headers stay intact")
	assert.Equal(t, []string{"claude-cli/2.1.3"}, redacted["User-Agent"])
	assert.Equal(t, []string{"text/event-stream", "application/json"}, redacted["Accept"], "multi-value headers keep every value")

	plain := snapshotHeaders(header, false)
	assert.Equal(t, header.Values("Authorization"), plain["Authorization"], "redaction disabled keeps the full secret")
}

func TestSnapshotHeadersDoesNotAliasInput(t *testing.T) {
	header := http.Header{"X-Test": {"a"}}
	copied := snapshotHeaders(header, false)
	header["X-Test"][0] = "changed"
	assert.Equal(t, []string{"a"}, copied["X-Test"])
}

func TestRedactQueryAndURL(t *testing.T) {
	assert.Equal(t, "beta=true", redactQuery("beta=true", true), "no sensitive key leaves the query untouched")
	masked := redactQuery("key=AIzaSyD-0123456789abcdefghijklmnop&alt=sse", true)
	assert.NotContains(t, masked, "0123456789abcdef")
	assert.Contains(t, masked, "alt=sse")
	assert.Equal(t, "key=short", redactQuery("key=short", false))

	maskedURL := redactURL("https://example.com/v1beta/models/x:generateContent?key=AIzaSyD-0123456789abcdefghijklmnop", true)
	assert.NotContains(t, maskedURL, "0123456789abcdef")
	assert.Equal(t, "https://example.com/v1/chat/completions", redactURL("https://example.com/v1/chat/completions", true))
}

func TestBuildBodyKeepsHeadAndTailWhenOverLimit(t *testing.T) {
	data := []byte(strings.Repeat("A", 100) + strings.Repeat("M", 800) + strings.Repeat("Z", 100))
	body := buildBody(data, int64(len(data)), "application/json", 200)

	require.True(t, body.Truncated)
	assert.Equal(t, strings.Repeat("A", 100), body.Text, "head is kept")
	assert.Equal(t, strings.Repeat("Z", 100), body.Tail, "tail is kept: truncation bugs show up at the end")
	assert.EqualValues(t, 800, body.OmittedBytes)
	assert.EqualValues(t, 1000, body.Size)
}

func TestBuildBodyWithinLimitIsComplete(t *testing.T) {
	body := buildBody([]byte(`{"a":1}`), 7, "application/json", 1024)
	assert.False(t, body.Truncated)
	assert.Equal(t, `{"a":1}`, body.Text)
	assert.Empty(t, body.Tail)
}

func TestBuildBodyDoesNotSplitMultibyteCharacters(t *testing.T) {
	data := []byte(strings.Repeat("你", 200))
	body := buildBody(data, int64(len(data)), "text/plain", 100)
	require.True(t, body.Truncated)
	assert.True(t, strings.ToValidUTF8(body.Text, "") == body.Text, "head must be valid UTF-8")
	assert.True(t, strings.ToValidUTF8(body.Tail, "") == body.Tail, "tail must be valid UTF-8")
	assert.NotContains(t, body.Text+body.Tail, "�")
}

func TestBuildBodyBinaryIsNotStored(t *testing.T) {
	png := append([]byte{0x89, 'P', 'N', 'G', 0, 0, 0, 0}, make([]byte, 64)...)
	byType := buildBody(png, int64(len(png)), "image/png", 1024)
	assert.True(t, byType.Binary)
	assert.Empty(t, byType.Text)
	assert.EqualValues(t, len(png), byType.Size)

	sniffed := buildBody(png, int64(len(png)), "", 1024)
	assert.True(t, sniffed.Binary, "NUL bytes mark the content binary even without a content type")
}

func TestBuildBodyReportsPrefixOnlyInput(t *testing.T) {
	body := buildBody([]byte("hello"), 100, "text/plain", 1024)
	assert.True(t, body.Truncated, "when only a prefix was supplied the body must say it is incomplete")
	assert.EqualValues(t, 95, body.OmittedBytes)
}

func TestHeadTailBufferKeepsEnds(t *testing.T) {
	buffer := newHeadTailBuffer(20, 1<<20)
	for i := 0; i < 100; i++ {
		_, err := buffer.Write([]byte{byte('a' + i%26)})
		require.NoError(t, err)
	}
	head, tail, total, skipped := buffer.snapshot()
	buffer.release()

	assert.False(t, skipped)
	assert.EqualValues(t, 100, total)
	assert.Equal(t, "abcdefghij", string(head))
	// bytes 90..99 -> letters at i%26 for i in 90..99
	var want []byte
	for i := 90; i < 100; i++ {
		want = append(want, byte('a'+i%26))
	}
	assert.Equal(t, string(want), string(tail), "tail is the most recent bytes in order, even after the ring wrapped")
}

func TestHeadTailBufferHandlesLargeWrites(t *testing.T) {
	buffer := newHeadTailBuffer(10, 1<<20)
	_, _ = buffer.Write([]byte("0123456789ABCDEFGHIJ0123456789"))
	head, tail, total, _ := buffer.snapshot()
	buffer.release()
	assert.EqualValues(t, 30, total)
	assert.Equal(t, "01234", string(head))
	assert.Equal(t, "56789", string(tail))
}

func TestBodyFromBufferSmallBodyIsComplete(t *testing.T) {
	buffer := newHeadTailBuffer(1024, 1<<20)
	_, _ = buffer.Write([]byte(`{"ok":true}`))
	body := bodyFromBuffer(buffer, "application/json")
	assert.False(t, body.Truncated)
	assert.Equal(t, `{"ok":true}`, body.Text)
}

func TestBodyFromBufferLargeBodyKeepsBothEnds(t *testing.T) {
	buffer := newHeadTailBuffer(20, 1<<20)
	payload := strings.Repeat("x", 500) + "END"
	_, _ = buffer.Write([]byte(payload))
	body := bodyFromBuffer(buffer, "text/plain")
	require.True(t, body.Truncated)
	assert.True(t, strings.HasSuffix(body.Tail, "END"), "the end of a long response must survive")
	assert.EqualValues(t, len(payload), body.Size)
}

func TestMemoryBudgetExhaustionSkipsBodyAndReleases(t *testing.T) {
	before := budget.Used()
	buffer := newHeadTailBuffer(1<<20, 100)
	_, err := buffer.Write([]byte(strings.Repeat("x", 500)))
	require.NoError(t, err, "a full budget must never turn into a write error that breaks the relay")
	body := bodyFromBuffer(buffer, "text/plain")

	assert.Equal(t, "memory_budget", body.Skipped)
	assert.EqualValues(t, 500, body.Size)
	assert.Equal(t, before, budget.Used(), "budget is returned after the snapshot")
}

func TestMemoryBudgetReleasedAfterNormalUse(t *testing.T) {
	before := budget.Used()
	buffer := newHeadTailBuffer(1024, 1<<20)
	_, _ = buffer.Write([]byte(strings.Repeat("y", 300)))
	assert.Greater(t, budget.Used(), before)
	_ = bodyFromBuffer(buffer, "text/plain")
	assert.Equal(t, before, budget.Used())
}
