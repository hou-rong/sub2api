//go:build unit

package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestKimiCodingK31PreservesNativeFieldsAndHeaderIdentity(t *testing.T) {
	for _, model := range []string{"k3.1-pro", "k3.1-pro-highspeed"} {
		for _, accountType := range []string{AccountTypeAPIKey, AccountTypeOAuth} {
			for _, effort := range []string{"medium", "max", "none"} {
				t.Run(model+"/"+accountType+"/"+effort, func(t *testing.T) {
					account := kimiAPIKeyTestAccount(71)
					if accountType == AccountTypeOAuth {
						account = kimiOAuthTestAccount(71)
					}
					account.Credentials["model_mapping"] = map[string]any{"public-kimi": model}
					account.Credentials[credKeyHeaderOverrideEnabled] = true
					overrides := map[string]any{"x-static": "kimi-test"}
					if accountType == AccountTypeAPIKey {
						overrides["x-end-user"] = "{{user_id}}/{{api_key_id}}/{{group_id}}/{{request_id}}"
					}
					account.Credentials[credKeyHeaderOverrides] = overrides
					body := []byte(fmt.Sprintf(`{"model":"public-kimi","reasoning_effort":%q,"messages":[{"role":"user","content":"calculate"},{"role":"system","tools":[{"type":"function","function":{"name":"Calculator","parameters":{"type":"object"}}}]}]}`, effort))
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					ctx := headerOverrideUserContext()
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body)).WithContext(ctx)
					upstream := &httpUpstreamRecorder{resp: &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"id":"chatcmpl","object":"chat.completion","model":"` + model + `","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":2}}`)),
					}}
					svc := &OpenAIGatewayService{httpUpstream: upstream, kimiTokenProvider: NewKimiTokenProvider(nil, nil)}
					result, err := svc.ForwardAsChatCompletions(ctx, c, account, body, "", "")
					require.NoError(t, err)
					require.Equal(t, model, result.UpstreamModel)
					require.Equal(t, model, gjson.GetBytes(upstream.lastBody, "model").String())
					require.Equal(t, effort, gjson.GetBytes(upstream.lastBody, "reasoning_effort").String())
					require.JSONEq(t, gjson.GetBytes(body, "messages").Raw, gjson.GetBytes(upstream.lastBody, "messages").Raw)
					if accountType == AccountTypeAPIKey {
						require.Equal(t, []string{"kimi-test"}, headerValuesFold(upstream.lastReq.Header, "x-static"))
						require.Equal(t, []string{"7/31/9/req-abc"}, headerValuesFold(upstream.lastReq.Header, "x-end-user"))
					} else {
						require.Empty(t, headerValuesFold(upstream.lastReq.Header, "x-static"))
						require.Equal(t, "device-123", upstream.lastReq.Header.Get("X-Msh-Device-Id"))
					}
				})
			}
		}
	}
}

func TestKimiProbesDoNotReportRequestIdentity(t *testing.T) {
	account := kimiAPIKeyTestAccount(71)
	account.Credentials[credKeyHeaderOverrideEnabled] = true
	account.Credentials[credKeyHeaderOverrides] = map[string]any{
		"x-end-user": "{{user_id}}/{{api_key_id}}/{{group_id}}/{{request_id}}",
		"x-static":   "kimi-test",
	}
	ctx := headerOverrideUserContext()
	usageHTTP := &kimiUsageHTTPStub{status: http.StatusOK, response: `{"usage":{"limit":"100","used":"10"}}`}
	usageService := &AccountUsageService{kimiTokenProvider: NewKimiTokenProvider(nil, nil), httpUpstream: usageHTTP}
	_, err := usageService.fetchKimiUsage(ctx, account)
	require.NoError(t, err)
	modelService := &AccountTestService{}
	modelsRequest, err := modelService.buildKimiUpstreamModelsRequest(ctx, account)
	require.NoError(t, err)
	for _, req := range []*http.Request{usageHTTP.request, modelsRequest} {
		require.Empty(t, headerValuesFold(req.Header, "x-end-user"))
		require.Equal(t, []string{"kimi-test"}, headerValuesFold(req.Header, "x-static"))
	}
	// The caller's context remains usable for subsequent real requests.
	headers := http.Header{}
	account.ApplyHeaderOverrides(ctx, headers)
	require.Equal(t, []string{"7/31/9/req-abc"}, headerValuesFold(headers, "x-end-user"))
	account.ApplyHeaderOverrides(context.Background(), headers)
	require.Empty(t, headerValuesFold(headers, "x-end-user"))
}
