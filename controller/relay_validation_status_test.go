package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Malformed client payloads must be reported as 400 invalid_request, not 500.
func TestRelayRejectsInvalidChatCompletionsBodyAsBadRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := map[string]string{
		"missing messages":    `{"model":"kimi-k3.1-pro","max_tokens":8}`,
		"negative max_tokens": `{"model":"kimi-k3.1-pro","messages":[{"role":"user","content":"hi"}],"max_tokens":-5}`,
		"string max_tokens":   `{"model":"kimi-k3.1-pro","messages":[{"role":"user","content":"hi"}],"max_tokens":"lots"}`,
		"string tools":        `{"model":"kimi-k3.1-pro","messages":[{"role":"user","content":"hi"}],"tools":"get_weather","max_tokens":8}`,
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/json")

			Relay(c, types.RelayFormatOpenAI)

			require.Equal(t, http.StatusBadRequest, recorder.Code)
			var payload struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
			assert.Equal(t, string(types.ErrorCodeInvalidRequest), payload.Error.Code)
		})
	}
}
