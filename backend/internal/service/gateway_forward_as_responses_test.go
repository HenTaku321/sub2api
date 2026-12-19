//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func responsesBridgeTestAccount(extra map[string]any) *Account {
	return &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: extra, Credentials: map[string]any{
		"api_key": "fixture-key", "base_url": "https://relay.example", "model_mapping": map[string]any{"public": "mapped-model"},
	}}
}

func TestForwardAsResponsesRemoveTools(t *testing.T) {
	const body = `{"model":"public","input":"hello","stream":true,"tool_choice":"auto","tools":[
		{"type":"web_search"},{"type":"image_generation"},{"type":"file_search"},{"type":"code_interpreter"},
		{"type":"function","name":"web_search"},
		{"type":"namespace","name":"app","tools":[{"type":"function","name":"lookup"}]},
		{"type":"local_shell","name":"shell"}
	]}`
	types := []string{"web_search", "image_generation", "file_search", "code_interpreter"}
	for mask := 0; mask < 1<<len(types); mask++ {
		t.Run(fmt.Sprintf("mask=%04b", mask), func(t *testing.T) {
			var remove []any
			var want []string
			for i, typ := range types {
				if mask&(1<<i) != 0 {
					remove = append(remove, typ)
					continue
				}
				if typ == "web_search" {
					typ = "web_search_20250305"
				}
				want = append(want, typ)
			}
			account := responsesBridgeTestAccount(map[string]any{"anthropic_responses_remove_tools": remove})
			stub := &queuedHTTPUpstreamStub{responses: []*http.Response{{
				StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(namespaceToolAnthropicStream())),
			}}}
			svc := &GatewayService{cfg: &config.Config{}, httpUpstream: stub}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
			_, err := svc.ForwardAsResponses(c.Request.Context(), c, account, []byte(body), nil)
			require.NoError(t, err)
			require.Contains(t, rec.Body.String(), "response.completed")
			require.Equal(t, 1, stub.callCount)
			var req apicompat.AnthropicRequest
			require.NoError(t, json.Unmarshal(stub.requestBodies[0], &req))
			require.Equal(t, "mapped-model", req.Model)
			require.JSONEq(t, `{"type":"auto"}`, string(req.ToolChoice))
			require.Len(t, req.Tools, len(want)+3)
			for i, typ := range want {
				require.Equal(t, typ, req.Tools[i].Type)
			}
			remaining := req.Tools[len(want):]
			require.Empty(t, remaining[0].Type)
			require.Equal(t, "web_search", remaining[0].Name)
			require.Equal(t, "app__lookup", remaining[1].Name)
			require.Equal(t, "local_shell", remaining[2].Type)
		})
	}
}

func TestForwardAsResponsesToolSettingsStayOnAccount(t *testing.T) {
	const body = `{"model":"public","input":"hello","tools":[{"type":"web_search"},{"type":"image_generation"}]}`
	const rejected = `{"error":{"message":"hosted tools are not supported"}}`
	stub := &queuedHTTPUpstreamStub{}
	svc := &GatewayService{cfg: &config.Config{}, httpUpstream: stub}
	configured := responsesBridgeTestAccount(map[string]any{"anthropic_responses_remove_tools": []string{"web_search"}})
	other := responsesBridgeTestAccount(nil)
	other.ID = 2
	for i, account := range []*Account{configured, other, configured} {
		if i == 2 {
			delete(configured.Extra, "anthropic_responses_remove_tools")
		}
		stub.responses = append(stub.responses, &http.Response{StatusCode: 500, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(rejected))})
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
		_, err := svc.ForwardAsResponses(c.Request.Context(), c, account, []byte(body), nil)
		var failover *UpstreamFailoverError
		require.ErrorAs(t, err, &failover)
		require.JSONEq(t, rejected, string(failover.ResponseBody))
		require.Equal(t, i+1, stub.callCount, "a tool rejection must not trigger an extra request")
		if i == 0 {
			require.JSONEq(t, `["image_generation"]`, gjson.GetBytes(stub.requestBodies[i], "tools.#.type").Raw)
		} else {
			require.JSONEq(t, `["web_search_20250305","image_generation"]`, gjson.GetBytes(stub.requestBodies[i], "tools.#.type").Raw)
		}
	}
}

func TestAnthropicResponsesOptionsScope(t *testing.T) {
	account := responsesBridgeTestAccount(map[string]any{
		"anthropic_responses_remove_tools":                 "web_search",
		"anthropic_responses_preserve_thinking_signatures": "true",
	})
	require.Zero(t, account.anthropicResponsesOptions())
	account.Extra["anthropic_responses_remove_tools"] = []any{"web_search", 123}
	account.Extra["anthropic_responses_preserve_thinking_signatures"] = true
	require.Equal(t, apicompat.ResponsesToAnthropicOptions{RemoveTools: []string{"web_search"}, PreserveThinkingSignatures: true}, account.anthropicResponsesOptions())
	account.Platform = PlatformOpenAI
	require.Zero(t, account.anthropicResponsesOptions())
	account.Platform, account.Type = PlatformAnthropic, AccountTypeOAuth
	require.Zero(t, account.anthropicResponsesOptions())
}

func TestForwardAsResponsesSignedToolRoundTrip(t *testing.T) {
	// The reported model can differ from both the public alias and the mapped model.
	payload := strings.Join([]string{
		"event: message_start\n" + `data: {"type":"message_start","message":{"id":"msg_1","model":"reported-model","content":[],"usage":{"input_tokens":10}}}`,
		"event: content_block_start\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		"event: content_block_delta\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed-"}}`,
		"event: content_block_delta\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"lookup"}}`,
		"event: content_block_stop\n" + `data: {"type":"content_block_stop","index":0}`,
		"event: content_block_start\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call_demo","name":"lookup","input":{}}}`,
		"event: content_block_stop\n" + `data: {"type":"content_block_stop","index":1}`,
		"event: message_delta\n" + `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
		"event: message_stop\n" + `data: {"type":"message_stop"}`,
	}, "\n\n") + "\n\n"
	for _, stream := range []string{"false", "true"} {
		t.Run("stream="+stream, func(t *testing.T) {
			account := responsesBridgeTestAccount(nil)
			upstream := &anthropicHTTPUpstreamRecorder{}
			svc := &GatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			forward := func(input string) string {
				t.Helper()
				body := `{"model":"public","tools":[{"type":"function","name":"lookup"}],"stream":` + stream + `,"input":[` + input + `]}`
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
				upstream.resp = &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(payload))}
				_, err := svc.ForwardAsResponses(c.Request.Context(), c, account, []byte(body), nil)
				require.NoError(t, err)
				return rec.Body.String()
			}

			const user = `{"role":"user","content":"hello"}`
			require.NotContains(t, forward(user), "anthropic-thinking-v1:")
			account.Extra = map[string]any{"anthropic_responses_preserve_thinking_signatures": true}
			response := forward(user)
			output := gjson.Get(response, "output")
			if stream == "true" {
				_, event, ok := strings.Cut(response, "event: response.completed\ndata: ")
				require.True(t, ok)
				output = gjson.Get(event, "response.output")
			}
			require.JSONEq(t, `["reasoning","function_call"]`, output.Get("#.type").Raw)
			require.Contains(t, output.Get("0.encrypted_content").String(), "anthropic-thinking-v1:")
			require.Equal(t, "call_demo", output.Get("1.call_id").String())

			history := user + "," + output.Get("0").Raw + "," + output.Get("1").Raw + `,{"type":"function_call_output","call_id":"call_demo","output":"ok"}`
			forward(history)
			wire := gjson.ParseBytes(upstream.lastBody)
			require.False(t, wire.Get("thinking").Exists())
			require.JSONEq(t, `["thinking","tool_use"]`, wire.Get("messages.1.content.#.type").Raw)
			require.Equal(t, "signed-lookup", wire.Get("messages.1.content.0.signature").String())
			require.Equal(t, "call_demo", wire.Get("messages.1.content.1.id").String())
			require.Equal(t, "call_demo", wire.Get("messages.2.content.0.tool_use_id").String())

			account.Extra = nil
			forward(history)
			require.JSONEq(t, `["tool_use"]`, gjson.GetBytes(upstream.lastBody, "messages.1.content.#.type").Raw)
		})
	}
}

func TestForwardAsResponsesAnthropicApplyPatch(t *testing.T) {
	const user = `{"role":"user","content":"Edit file.txt"}`
	const customTool = `{"type":"custom","name":"apply_patch","description":"This is a FREEFORM tool, so do not wrap the patch in JSON.","format":{"type":"grammar","syntax":"lark","definition":"start: begin_patch hunk+ end_patch"}}`
	const patch = "*** Begin Patch\n*** Update File: file.txt\n@@\n-old\n+new \"text\"\n*** End Patch\n"
	args, err := json.Marshal(map[string]string{"input": patch})
	require.NoError(t, err)
	payload := strings.Join([]string{
		"event: message_start\n" + `data: {"type":"message_start","message":{"id":"msg_1","model":"gemini-4-neon-cc-format","content":[],"usage":{"input_tokens":10}}}`,
		"event: content_block_start\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_edit","name":"apply_patch","input":{}}}`,
		"event: content_block_delta\n" + fmt.Sprintf(`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%q}}`, args),
		"event: content_block_stop\n" + `data: {"type":"content_block_stop","index":0}`,
		"event: message_delta\n" + `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
		"event: message_stop\n" + `data: {"type":"message_stop"}`,
	}, "\n\n") + "\n\n"
	account := responsesBridgeTestAccount(map[string]any{"anthropic_responses_remove_tools": []string{"web_search"}})
	account.Credentials["model_mapping"] = map[string]any{"gemini-4-neon-any": "gemini-4-neon-cc-format"}
	upstream := &anthropicHTTPUpstreamRecorder{}
	svc := &GatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	forward := func(t *testing.T, stream bool, tools, input string) (gjson.Result, string) {
		t.Helper()
		body := fmt.Sprintf(`{"model":"gemini-4-neon-any","tools":[{"type":"web_search"},%s],"stream":%t,"input":[%s]}`, tools, stream, input)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
		upstream.resp = &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(payload))}
		_, err := svc.ForwardAsResponses(c.Request.Context(), c, account, []byte(body), nil)
		require.NoError(t, err)
		return gjson.ParseBytes(upstream.lastBody), rec.Body.String()
	}
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			wire, response := forward(t, stream, customTool, user)
			require.Equal(t, "gemini-4-neon-cc-format", wire.Get("model").String())
			require.JSONEq(t, `["apply_patch"]`, wire.Get("tools.#.name").Raw)
			tool := wire.Get("tools.0")
			require.Equal(t, "string", tool.Get("input_schema.properties.input.type").String())
			require.JSONEq(t, `["input"]`, tool.Get("input_schema.required").Raw)
			call := gjson.Get(response, "output.0")
			if stream {
				require.NotContains(t, response, "response.function_call_arguments")
				_, done, ok := strings.Cut(response, "event: response.custom_tool_call_input.done\ndata: ")
				require.True(t, ok)
				require.Equal(t, patch, gjson.Get(done, "input").String())
				_, completed, ok := strings.Cut(response, "event: response.completed\ndata: ")
				require.True(t, ok)
				call = gjson.Get(completed, "response.output.0")
			}
			require.Equal(t, "custom_tool_call", call.Get("type").String())
			require.Equal(t, "apply_patch", call.Get("name").String())
			require.Equal(t, "toolu_edit", call.Get("call_id").String())
			require.Equal(t, patch, call.Get("input").String())
			history := user + "," + call.Raw + `,{"type":"custom_tool_call_output","call_id":"toolu_edit","output":"ok"}`
			next, _ := forward(t, stream, customTool, history)
			require.Equal(t, "toolu_edit", next.Get("messages.1.content.0.id").String())
			require.Equal(t, patch, next.Get("messages.1.content.0.input.input").String())
			require.Equal(t, "toolu_edit", next.Get("messages.2.content.0.tool_use_id").String())
			description := tool.Get("description").String()
			require.NotContains(t, description, "do not wrap the patch in JSON")
			require.Contains(t, description, "input")
			require.Contains(t, description, "*** Begin Patch")
			require.Contains(t, description, "*** End Patch")
		})
	}
	t.Run("ordinary function and unrelated custom tool", func(t *testing.T) {
		wire, response := forward(t, false, `{"type":"function","name":"apply_patch","description":"My editor"},{"type":"custom","name":"other","description":"Other tool"}`, user)
		require.JSONEq(t, `["My editor","Other tool"]`, wire.Get("tools.#.description").Raw)
		require.Equal(t, "function_call", gjson.Get(response, "output.0.type").String())
	})
}

func TestAdaptResponsesClientToolsForAnthropic_FlattensNamespace(t *testing.T) {
	t.Parallel()

	body := []byte(`{
		"model":"claude-fable-5",
		"input":[{"type":"function_call","call_id":"call_1","namespace":"codex_app","name":"read_thread","arguments":"{}"}],
		"tools":[{"type":"namespace","name":"codex_app","tools":[{"type":"function","name":"read_thread","description":"Read a task","parameters":{"type":"object","properties":{}}}]}]
	}`)

	adapted, mapping, err := adaptResponsesClientToolsForAnthropic(body)
	require.NoError(t, err)
	require.Equal(t, apicompat.ResponsesNamespaceName{Namespace: "codex_app", Name: "read_thread"}, mapping.NamespaceTools["codex_app__read_thread"])

	var request map[string]any
	require.NoError(t, json.Unmarshal(adapted, &request))
	tools := request["tools"].([]any)
	require.Len(t, tools, 1)
	tool := tools[0].(map[string]any)
	require.Equal(t, "function", tool["type"])
	require.Equal(t, "codex_app__read_thread", tool["name"])

	input := request["input"].([]any)
	call := input[0].(map[string]any)
	require.Equal(t, "codex_app__read_thread", call["name"])
	require.NotContains(t, call, "namespace")
}

func TestAdaptResponsesClientToolsForAnthropic_LiftsAdditionalTools(t *testing.T) {
	body := []byte(`{
		"model":"claude-fable-5",
		"input":[
			{"type":"additional_tools","tools":[
				{"type":"custom","name":"exec","description":"Run a command"},
				{"type":"namespace","name":"codex_app","tools":[
					{"type":"function","name":"read_thread","parameters":{"type":"object"}}
				]}
			]},
			{"type":"message","role":"user","content":[{"type":"input_text","text":"inspect"}]}
		]
	}`)

	adapted, mapping, err := adaptResponsesClientToolsForAnthropic(body)
	require.NoError(t, err)
	require.True(t, mapping.CustomTools["exec"])
	require.Equal(t, apicompat.ResponsesNamespaceName{Namespace: "codex_app", Name: "read_thread"}, mapping.NamespaceTools["codex_app__read_thread"])

	var request map[string]any
	require.NoError(t, json.Unmarshal(adapted, &request))
	tools := request["tools"].([]any)
	require.Len(t, tools, 2)
	require.Equal(t, "function", tools[0].(map[string]any)["type"])
	require.Equal(t, "codex_app__read_thread", tools[1].(map[string]any)["name"])

	input := request["input"].([]any)
	require.Len(t, input, 1)
	require.Equal(t, "message", input[0].(map[string]any)["type"])
}

// Codex 的 codex_app 工具（如 automation_update）把 parameters 根节点声明成对象
// 联合；Responses→Anthropic 转换后 input_schema 顶部不能再出现联合关键字。
func TestAdaptResponsesClientToolsForAnthropic_FlattensRootUnionSchema(t *testing.T) {
	t.Parallel()

	body := []byte(`{
		"model":"claude-opus-5",
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"create an automation"}]}],
		"tools":[{"type":"namespace","name":"codex_app","tools":[{
			"type":"function",
			"name":"automation_update",
			"description":"Create, update, view, or delete recurring automations",
			"parameters":{"oneOf":[
				{"type":"object","properties":{"mode":{"enum":["view"]},"id":{"type":"string"}},"required":["mode","id"]},
				{"type":"object","properties":{"mode":{"enum":["update"]},"id":{"type":"string"}},"required":["mode","id"]}
			]}
		}]}]
	}`)

	adapted, _, err := adaptResponsesClientToolsForAnthropic(body)
	require.NoError(t, err)

	var responsesReq apicompat.ResponsesRequest
	require.NoError(t, json.Unmarshal(adapted, &responsesReq))

	claudeReq, err := apicompat.ResponsesToAnthropicRequest(&responsesReq)
	require.NoError(t, err)
	require.Len(t, claudeReq.Tools, 1)

	tool := claudeReq.Tools[0]
	require.Equal(t, "codex_app__automation_update", tool.Name)

	var schema map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(tool.InputSchema, &schema))
	require.JSONEq(t, `"object"`, string(schema["type"]))
	require.NotContains(t, schema, "oneOf")
	require.NotContains(t, schema, "anyOf")
	require.NotContains(t, schema, "allOf")
	require.JSONEq(t, `["mode","id"]`, string(schema["required"]))

	wire, err := json.Marshal(tool)
	require.NoError(t, err)
	require.NotContains(t, string(wire), `"input_schema":{"oneOf"`)
	require.NotContains(t, string(wire), `"input_schema":{"anyOf"`)
	require.NotContains(t, string(wire), `"input_schema":{"allOf"`)
}

func namespaceToolAnthropicStream() string {
	return strings.Join([]string{
		`event: message_start`,
		`data: {"type":"message_start","message":{"id":"msg_namespace","type":"message","role":"assistant","content":[],"model":"claude-fable-5","stop_reason":"","usage":{"input_tokens":10}}}`,
		``,
		`event: content_block_start`,
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_namespace","name":"codex_app__read_thread","input":{"thread_id":"123"}}}`,
		``,
		`event: content_block_stop`,
		`data: {"type":"content_block_stop","index":0}`,
		``,
		`event: message_delta`,
		`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
		``,
		`event: message_stop`,
		`data: {"type":"message_stop"}`,
		``,
	}, "\n")
}

func namespaceToolMapping() apicompat.ResponsesClientToolMapping {
	return apicompat.ResponsesClientToolMapping{NamespaceTools: map[string]apicompat.ResponsesNamespaceName{
		"codex_app__read_thread": {Namespace: "codex_app", Name: "read_thread"},
	}}
}

func TestHandleResponsesBufferedStreamingResponse_RestoresNamespaceTool(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	resp := &http.Response{Body: io.NopCloser(strings.NewReader(namespaceToolAnthropicStream()))}

	svc := &GatewayService{}
	_, err := svc.handleResponsesBufferedStreamingResponse(resp, c, "claude-fable-5", "claude-fable-5", nil, time.Now(), namespaceToolMapping())
	require.NoError(t, err)
	require.Contains(t, rec.Body.String(), `"type":"function_call"`)
	require.Contains(t, rec.Body.String(), `"name":"read_thread"`)
	require.Contains(t, rec.Body.String(), `"namespace":"codex_app"`)
	require.NotContains(t, rec.Body.String(), `"name":"codex_app__read_thread"`)
}

func TestHandleResponsesBufferedStreamingResponse_ToolArgumentsAreValidJSON(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	resp := &http.Response{Body: io.NopCloser(strings.NewReader(toolAnthropicSSEStream()))}

	_, err := (&GatewayService{}).handleResponsesBufferedStreamingResponse(resp, c, "claude-fable-5", "claude-fable-5", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
	require.NoError(t, err)

	var body struct {
		Output []struct {
			Type      string `json:"type"`
			Arguments string `json:"arguments"`
		} `json:"output"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Output, 1)
	require.Equal(t, "function_call", body.Output[0].Type)
	require.JSONEq(t, `{"query":"status"}`, body.Output[0].Arguments)
}

func TestAppendRawJSON_EmptyObjectPlaceholder(t *testing.T) {
	t.Parallel()

	fragment := `{"query":"status"}`
	require.JSONEq(t, fragment, string(appendRawJSON(json.RawMessage("{ \n\t }"), fragment)))
	require.Equal(t, `{"existing":true}{"query":"status"}`, string(appendRawJSON(json.RawMessage(`{"existing":true}`), fragment)))
}

func TestHandleResponsesStreamingResponse_RestoresNamespaceTool(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	resp := &http.Response{Body: io.NopCloser(strings.NewReader(namespaceToolAnthropicStream()))}

	svc := &GatewayService{}
	_, err := svc.handleResponsesStreamingResponse(resp, c, "claude-fable-5", "claude-fable-5", nil, time.Now(), namespaceToolMapping())
	require.NoError(t, err)
	require.Contains(t, rec.Body.String(), `response.output_item.added`)
	require.Contains(t, rec.Body.String(), `"name":"read_thread"`)
	require.Contains(t, rec.Body.String(), `"namespace":"codex_app"`)
	require.NotContains(t, rec.Body.String(), `"name":"codex_app__read_thread"`)
}

func TestExtractResponsesReasoningEffortFromBody(t *testing.T) {
	t.Parallel()

	got := ExtractResponsesReasoningEffortFromBody([]byte(`{"model":"claude-sonnet-4.5","reasoning":{"effort":"HIGH"}}`))
	require.NotNil(t, got)
	require.Equal(t, "high", *got)

	maxGot := ExtractResponsesReasoningEffortFromBody([]byte(`{"model":"deepseek-v4-pro","reasoning":{"effort":"max"}}`))
	require.NotNil(t, maxGot)
	require.Equal(t, "max", *maxGot)

	mappedMax := ExtractResponsesReasoningEffortFromBody(
		[]byte(`{"model":"public-alias","reasoning":{"effort":"max"}}`),
		"provider/glm-5.2",
		"public-alias",
	)
	require.NotNil(t, mappedMax)
	require.Equal(t, "max", *mappedMax)

	legacyMax := ExtractResponsesReasoningEffortFromBody([]byte(`{"model":"gpt-5.5","reasoning":{"effort":"max"}}`))
	require.NotNil(t, legacyMax)
	require.Equal(t, "xhigh", *legacyMax)

	require.Nil(t, ExtractResponsesReasoningEffortFromBody([]byte(`{"model":"claude-sonnet-4.5"}`)))
}

func TestHandleResponsesBufferedStreamingResponse_PreservesMessageStartCacheUsage(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	resp := &http.Response{
		Header: http.Header{"x-request-id": []string{"rid_buffered"}},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`event: message_start`,
			`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4.5","stop_reason":"","usage":{"input_tokens":12,"cache_read_input_tokens":9,"cache_creation_input_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":3}}}}`,
			``,
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"hello"}}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`,
			``,
		}, "\n"))),
	}

	svc := &GatewayService{}
	result, err := svc.handleResponsesBufferedStreamingResponse(resp, c, "claude-sonnet-4.5", "claude-sonnet-4.5", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 12, result.Usage.InputTokens)
	require.Equal(t, 7, result.Usage.OutputTokens)
	require.Equal(t, 9, result.Usage.CacheReadInputTokens)
	require.Equal(t, 5, result.Usage.CacheCreationInputTokens)
	require.Equal(t, 2, result.Usage.CacheCreation5mTokens)
	require.Equal(t, 3, result.Usage.CacheCreation1hTokens)
	require.Contains(t, rec.Body.String(), `"cached_tokens":9`)
}

func TestHandleResponsesStreamingResponse_PreservesMessageStartCacheUsage(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	resp := &http.Response{
		Header: http.Header{"x-request-id": []string{"rid_stream"}},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`event: message_start`,
			`data: {"type":"message_start","message":{"id":"msg_2","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4.5","stop_reason":"","usage":{"input_tokens":20,"cache_read_input_tokens":11,"cache_creation_input_tokens":4}}}`,
			``,
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"hello"}}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":8}}`,
			``,
			`event: message_stop`,
			`data: {"type":"message_stop"}`,
			``,
		}, "\n"))),
	}

	svc := &GatewayService{}
	result, err := svc.handleResponsesStreamingResponse(resp, c, "claude-sonnet-4.5", "claude-sonnet-4.5", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 20, result.Usage.InputTokens)
	require.Equal(t, 8, result.Usage.OutputTokens)
	require.Equal(t, 11, result.Usage.CacheReadInputTokens)
	require.Equal(t, 4, result.Usage.CacheCreationInputTokens)
	require.Contains(t, rec.Body.String(), `response.completed`)
}

func TestHandleResponsesStreamingResponse_NormalizesTerminalUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name              string
		startUsage        string
		deltaUsage        string
		wantInput         int
		wantOutput        int
		wantCached        int
		wantCacheCreation int
	}{
		{
			name:       "cache_read_input_tokens full cache",
			startUsage: `"input_tokens":173306,"prompt_tokens":173306`,
			deltaUsage: `"input_tokens":0,"output_tokens":8,"prompt_tokens":173306,"cache_read_input_tokens":173306`,
			wantOutput: 8,
			wantCached: 173306,
		},
		{
			name:       "cached_tokens full cache",
			startUsage: `"input_tokens":173306,"prompt_tokens":173306`,
			deltaUsage: `"input_tokens":0,"output_tokens":8,"prompt_tokens":173306,"cached_tokens":173306`,
			wantOutput: 8,
			wantCached: 173306,
		},
		{
			name:       "prompt_tokens_details full cache",
			startUsage: `"input_tokens":173306,"prompt_tokens":173306`,
			deltaUsage: `"input_tokens":0,"output_tokens":8,"prompt_tokens":173306,"prompt_tokens_details":{"cached_tokens":173306}`,
			wantOutput: 8,
			wantCached: 173306,
		},
		{
			name:       "DeepSeek input total with hit and miss buckets",
			startUsage: `"input_tokens":0`,
			deltaUsage: `"input_tokens":1200,"output_tokens":30,"prompt_cache_hit_tokens":800,"prompt_cache_miss_tokens":400`,
			wantInput:  400,
			wantOutput: 30,
			wantCached: 800,
		},
		{
			name:       "OpenAI prompt total with cached details",
			startUsage: `"input_tokens":0`,
			deltaUsage: `"prompt_tokens":1200,"output_tokens":30,"prompt_tokens_details":{"cached_tokens":800}`,
			wantInput:  400,
			wantOutput: 30,
			wantCached: 800,
		},
		{
			name:              "cache creation only without prompt total or miss bucket keeps independent input",
			startUsage:        `"input_tokens":1200`,
			deltaUsage:        `"input_tokens":0,"output_tokens":30,"cache_creation_input_tokens":800`,
			wantInput:         1200,
			wantOutput:        30,
			wantCacheCreation: 800,
		},
		{
			name:       "explicit aggregate caps contradictory TTL breakdown",
			startUsage: `"input_tokens":10,"cache_creation_input_tokens":100,"cache_creation":{"ephemeral_1h_input_tokens":200}`,
			deltaUsage: `"output_tokens":7,"cache_creation":{"ephemeral_1h_input_tokens":200}`,
			wantInput:  10, wantOutput: 7, wantCacheCreation: 100,
		},
		{
			name:       "explicit zero falls back to TTL breakdown",
			startUsage: `"input_tokens":10,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_1h_input_tokens":200}`,
			deltaUsage: `"output_tokens":7,"cache_creation":{"ephemeral_1h_input_tokens":200}`,
			wantInput:  10, wantOutput: 7, wantCacheCreation: 200,
		},
		{
			name:       "null aggregate and TTL preserve partial snapshots",
			startUsage: `"input_tokens":10,"cache_creation_input_tokens":null,"cache_creation":{"ephemeral_5m_input_tokens":20,"ephemeral_1h_input_tokens":null}`,
			deltaUsage: `"output_tokens":7,"cache_creation_input_tokens":null,"cache_creation":{"ephemeral_5m_input_tokens":null,"ephemeral_1h_input_tokens":30}`,
			wantInput:  10, wantOutput: 7, wantCacheCreation: 50,
		},
		{
			name:       "null does not clear explicit aggregate zero",
			startUsage: `"input_tokens":10,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_1h_input_tokens":200}`,
			deltaUsage: `"output_tokens":7,"cache_creation_input_tokens":null,"cache_creation":{"ephemeral_1h_input_tokens":null}`,
			wantInput:  10, wantOutput: 7, wantCacheCreation: 200,
		},
		{
			name:       "zero placeholders preserve normalized prompt total",
			startUsage: `"input_tokens":100,"prompt_tokens":100,"cache_read_input_tokens":30,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":20}`,
			deltaUsage: `"input_tokens":0,"output_tokens":7,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_1h_input_tokens":10}`,
			wantInput:  40, wantOutput: 7, wantCached: 30, wantCacheCreation: 30,
		},
	}

	for _, tt := range tests {
		for _, terminal := range []string{"message_stop", "eof"} {
			t.Run(tt.name+"/"+terminal, func(t *testing.T) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				lines := []string{
					`event: message_start`,
					`data: {"type":"message_start","message":{"id":"msg_usage","type":"message","role":"assistant","content":[],"model":"k3","stop_reason":"","usage":{` + tt.startUsage + `}}}`,
					``,
					`event: message_delta`,
					`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{` + tt.deltaUsage + `}}`,
					``,
				}
				if terminal == "message_stop" {
					lines = append(lines, `event: message_stop`, `data: {"type":"message_stop"}`, ``)
				}
				resp := &http.Response{Body: io.NopCloser(strings.NewReader(strings.Join(lines, "\n")))}

				result, err := (&GatewayService{}).handleResponsesStreamingResponse(resp, c, "k3", "k3", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
				require.NoError(t, err)
				require.Equal(t, tt.wantInput, result.Usage.InputTokens)
				require.Equal(t, tt.wantCached, result.Usage.CacheReadInputTokens)
				require.Equal(t, tt.wantCacheCreation, result.Usage.CacheCreationInputTokens)

				var completed apicompat.ResponsesStreamEvent
				for _, line := range strings.Split(rec.Body.String(), "\n") {
					if !strings.HasPrefix(line, "data: ") {
						continue
					}
					var event apicompat.ResponsesStreamEvent
					require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event))
					if event.Type == "response.completed" {
						completed = event
					}
				}
				require.NotNil(t, completed.Response)
				require.NotNil(t, completed.Response.Usage)
				require.Equal(t, tt.wantInput+tt.wantCached+tt.wantCacheCreation, completed.Response.Usage.InputTokens)
				require.Equal(t, tt.wantOutput, completed.Response.Usage.OutputTokens)
				require.Equal(t, completed.Response.Usage.InputTokens+tt.wantOutput, completed.Response.Usage.TotalTokens)
				require.Equal(t, tt.wantCacheCreation, completed.Response.Usage.CacheCreationInputTokens)
				if tt.wantCached == 0 {
					require.Nil(t, completed.Response.Usage.InputTokensDetails)
				} else {
					require.Equal(t, tt.wantCached, completed.Response.Usage.InputTokensDetails.CachedTokens)
				}
			})
		}
	}
}

func TestParseAnthropicSSEField(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		line      string
		field     string
		wantValue string
		wantOK    bool
	}{
		{
			name:      "standard format with space",
			line:      "event: message_start",
			field:     "event",
			wantValue: "message_start",
			wantOK:    true,
		},
		{
			name:      "compact format without space",
			line:      "event:message_start",
			field:     "event",
			wantValue: "message_start",
			wantOK:    true,
		},
		{
			name:      "data field with space",
			line:      "data: {\"type\":\"message_start\"}",
			field:     "data",
			wantValue: "{\"type\":\"message_start\"}",
			wantOK:    true,
		},
		{
			name:      "data field without space",
			line:      "data:{\"type\":\"message_start\"}",
			field:     "data",
			wantValue: "{\"type\":\"message_start\"}",
			wantOK:    true,
		},
		{
			name:      "field with multiple spaces after colon",
			line:      "event:  message_delta",
			field:     "event",
			wantValue: "message_delta",
			wantOK:    true,
		},
		{
			name:      "wrong field name",
			line:      "event: message_start",
			field:     "data",
			wantValue: "",
			wantOK:    false,
		},
		{
			name:      "empty line",
			line:      "",
			field:     "event",
			wantValue: "",
			wantOK:    false,
		},
		{
			name:      "line without colon",
			line:      "invalid line",
			field:     "event",
			wantValue: "",
			wantOK:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotValue, gotOK := parseAnthropicSSEField(tt.line, tt.field)
			require.Equal(t, tt.wantOK, gotOK, "parseAnthropicSSEField() ok")
			require.Equal(t, tt.wantValue, gotValue, "parseAnthropicSSEField() value")
		})
	}
}

func TestHandleResponsesBufferedStreamingResponse_CompactSSEFormat(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	// Simulate compact SSE format without spaces after colons (e.g. Kimi API)
	resp := &http.Response{
		Header: http.Header{"x-request-id": []string{"rid_compact"}},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`event:message_start`,
			`data:{"type":"message_start","message":{"id":"msg_compact","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4.5","stop_reason":"","usage":{"input_tokens":10}}}`,
			``,
			`event:content_block_start`,
			`data:{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"OK"}}`,
			``,
			`event:message_delta`,
			`data:{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			``,
		}, "\n"))),
	}

	svc := &GatewayService{}
	result, err := svc.handleResponsesBufferedStreamingResponse(resp, c, "claude-sonnet-4.5", "claude-sonnet-4.5", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 10, result.Usage.InputTokens)
	require.Equal(t, 5, result.Usage.OutputTokens)
}

func TestHandleResponsesStreamingResponse_CompactSSEFormat(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	// Simulate compact SSE format without spaces after colons (e.g. Kimi API)
	resp := &http.Response{
		Header: http.Header{"x-request-id": []string{"rid_compact_stream"}},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`event:message_start`,
			`data:{"type":"message_start","message":{"id":"msg_compact_stream","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4.5","stop_reason":"","usage":{"input_tokens":15}}}`,
			``,
			`event:content_block_start`,
			`data:{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"OK"}}`,
			``,
			`event:message_delta`,
			`data:{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":6}}`,
			``,
			`event:message_stop`,
			`data:{"type":"message_stop"}`,
			``,
		}, "\n"))),
	}

	svc := &GatewayService{}
	result, err := svc.handleResponsesStreamingResponse(resp, c, "claude-sonnet-4.5", "claude-sonnet-4.5", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 15, result.Usage.InputTokens)
	require.Equal(t, 6, result.Usage.OutputTokens)
	require.Contains(t, rec.Body.String(), `response.completed`)
}

func TestClaude55ResponsesSignedThinkingBufferedAndStreamed(t *testing.T) {
	payload := strings.Join([]string{
		"event: message_start\n" + `data: {"type":"message_start","message":{"id":"msg_1","model":"claude-opus-5-5","content":[],"usage":{"input_tokens":10}}}`,
		"event: content_block_start\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		"event: content_block_delta\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed"}}`,
		"event: content_block_stop\n" + `data: {"type":"content_block_stop","index":0}`,
		"event: content_block_start\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		"event: content_block_delta\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"ok"}}`,
		"event: content_block_stop\n" + `data: {"type":"content_block_stop","index":1}`,
		"event: message_delta\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
		"event: message_stop\n" + `data: {"type":"message_stop"}`,
	}, "\n\n") + "\n\n"
	for _, model := range []string{"claude-opus-5-5", "claude-sonnet-5-5"} {
		modelPayload := strings.ReplaceAll(payload, "claude-opus-5-5", model)
		for _, stream := range []bool{false, true} {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(modelPayload))}
			svc := &GatewayService{}
			var err error
			if stream {
				_, err = svc.handleResponsesStreamingResponse(resp, c, "public-claude", model, nil, time.Now(), apicompat.ResponsesClientToolMapping{})
			} else {
				_, err = svc.handleResponsesBufferedStreamingResponse(resp, c, "public-claude", model, nil, time.Now(), apicompat.ResponsesClientToolMapping{})
			}
			require.NoError(t, err)
			require.Contains(t, rec.Body.String(), "anthropic-thinking-v1:")
			require.Contains(t, rec.Body.String(), "public-claude")
			require.Contains(t, rec.Body.String(), `"text":"ok"`)
		}
	}
}

func TestClaude55BridgeUsesMappedModelBeforeThinkingConversion(t *testing.T) {
	for _, model := range []string{"claude-opus-5-5", "claude-sonnet-5-5"} {
		for _, chat := range []bool{false, true} {
			for _, forced := range []bool{false, true} {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				body := `{"model":"public-claude","input":"hello","reasoning":{"effort":"xhigh"}}`
				if chat {
					body = `{"model":"public-claude","messages":[{"role":"user","content":"hello"}],"reasoning_effort":"xhigh"}`
				}
				if forced {
					body = body[:len(body)-1] + `,"tool_choice":"required","tools":[{"type":"function","name":"lookup","function":{"name":"lookup"}}]}`
				}
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
				upstream := &anthropicHTTPUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(namespaceToolAnthropicStream()))}}
				svc := &GatewayService{cfg: &config.Config{}, httpUpstream: upstream}
				account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-key", "model_mapping": map[string]any{"public-claude": model}}}
				var err error
				var result *ForwardResult
				if chat {
					result, err = svc.ForwardAsChatCompletions(context.Background(), c, account, []byte(body), nil)
				} else {
					result, err = svc.ForwardAsResponses(context.Background(), c, account, []byte(body), nil)
				}
				if forced {
					require.Error(t, err)
					require.Equal(t, 400, rec.Code)
					require.Nil(t, upstream.lastReq)
				} else {
					require.NoError(t, err)
					require.NotNil(t, result)
					require.NotNil(t, upstream.lastReq)
					require.Equal(t, model, gjson.GetBytes(upstream.lastBody, "model").String())
					require.Equal(t, "adaptive", gjson.GetBytes(upstream.lastBody, "thinking.type").String())
					require.Equal(t, "xhigh", gjson.GetBytes(upstream.lastBody, "output_config.effort").String())
					require.False(t, gjson.GetBytes(upstream.lastBody, "thinking.budget_tokens").Exists())
				}
			}
		}
	}
}

func TestHandleResponsesBufferedStreamingResponse_ThinkingTokensBecomeReasoningTokens(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	resp := &http.Response{
		Header: http.Header{"x-request-id": []string{"rid_buffered_thinking"}},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`event: message_start`,
			`data: {"type":"message_start","message":{"id":"msg_t","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4.5","stop_reason":"","usage":{"input_tokens":12,"output_tokens":1}}}`,
			``,
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"hello"}}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":120,"output_tokens_details":{"thinking_tokens":40}}}`,
			``,
		}, "\n"))),
	}

	result, err := (&GatewayService{}).handleResponsesBufferedStreamingResponse(resp, c, "claude-sonnet-4.5", "claude-sonnet-4.5", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
	require.NoError(t, err)
	require.Equal(t, 120, result.Usage.OutputTokens)
	require.Equal(t, int64(120), gjson.Get(rec.Body.String(), "usage.output_tokens").Int())
	require.Equal(t, int64(40), gjson.Get(rec.Body.String(), "usage.output_tokens_details.reasoning_tokens").Int())
}
