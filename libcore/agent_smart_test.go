package libcore

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-shared/agentmcp"
)

type smartAuditHost struct{ recorded atomic.Int32 }

func (h *smartAuditHost) HandleRpc(method, params string) (string, error) {
	if method == "agent/runtime/audit" && strings.Contains(params, "agent/smart/") && strings.Contains(params, `"success":true`) {
		h.recorded.Add(1)
	}
	return "{}", nil
}

func TestSmartRuntimeLocalMCP(t *testing.T) {
	_ = setupTempDirs(t)
	core := `{"log":{"level":"error"},"outbounds":[{"type":"smart","tag":"proxy","outbounds":["node_1"],"url":"http://127.0.0.1:1/","settings":{"fastFailover":false}},{"type":"http","tag":"node_1","server":"127.0.0.1","server_port":1}],"route":{"final":"proxy"}}`
	if err := Start(core, -1, nil); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	h := &smartAuditHost{}
	SetAgentHostBridge(h)
	defer SetAgentHostBridge(nil)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	url := "http://" + ln.Addr().String() + "/mcp"
	ln.Close()
	keys, err := agentmcp.NewSecrets()
	if err != nil {
		t.Fatal(err)
	}
	configure := func(scope string) {
		data, _ := json.Marshal(struct {
			agentmcp.Config
			agentmcp.Secrets
		}{agentmcp.Config{Local: true, LocalPort: port, Permission: scope}, keys})
		if err := ConfigureRemoteMcp(string(data)); err != nil {
			t.Fatal(err)
		}
	}
	client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	call := func(action string, dry, success bool) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "hacbox_nodes", "arguments": map[string]any{"action": "smart-" + action, "dryRun": dry}}})
		req, _ := http.NewRequest("POST", url, strings.NewReader(string(body)))
		req.Header.Set("Authorization", "Bearer "+keys.BearerToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var env struct{ Result struct{ IsError *bool } }
		if json.Unmarshal(raw, &env) != nil || env.Result.IsError == nil || *env.Result.IsError == success || strings.Contains(string(raw), keys.BearerToken) {
			t.Fatalf("%s: unexpected runtime response", action)
		}
	}
	configure("readonly")
	call("probe", false, false)
	configure("control")
	for _, action := range []string{"probe", "reset"} {
		call(action, true, true)
		call(action, false, true)
	}
	if h.recorded.Load() != 2 {
		t.Fatal("runtime audit or dry run")
	}
	if err := StopForReload(); err != nil {
		t.Fatal(err)
	}
	if err := Start(`{"outbounds":[{"type":"direct","tag":"direct"}]}`, -1, nil); err != nil {
		t.Fatal(err)
	}
	call("probe", true, false)
	call("reset", false, false)
}
