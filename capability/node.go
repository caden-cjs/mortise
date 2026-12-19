// Package capability projects an explicit read-only HTTP capability catalog into agent tools.
package capability

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

const MaxBytes = 1 << 20

type Field struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}
type Capability struct {
	ID          string           `json:"id"`
	Version     string           `json:"version"`
	Output      string           `json:"output"`
	Permission  string           `json:"permission"`
	Description string           `json:"description"`
	Effect      string           `json:"effect"`
	Path        string           `json:"path"`
	Properties  map[string]Field `json:"properties"`
	Required    []string         `json:"required"`
}
type Manifest struct {
	Version      int          `json:"version"`
	Instance     string       `json:"instance"`
	Origin       string       `json:"origin"`
	Capabilities []Capability `json:"capabilities"`
}
type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Next    string `json:"next"`
}
type Result struct {
	Instance    string          `json:"instance"`
	Capability  string          `json:"capability"`
	Status      string          `json:"status"`
	Data        json.RawMessage `json:"data,omitempty"`
	OperationID string          `json:"operationId,omitempty"`
	Error       *Problem        `json:"error,omitempty"`
}
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Meta        map[string]any `json:"_meta"`
}
type Node struct {
	instance, origin, credential string
	catalog                      map[string]Capability
	client                       *http.Client
}

var id = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)
var key = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]{0,63}$`)
var pathRE = regexp.MustCompile(`^(/[a-zA-Z0-9_-]+)+$`)

func Load(path, credential string) (*Node, error) {
	file, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer file.Close()
	b, e := limited(file)
	if e != nil {
		return nil, e
	}
	return New(b, credential)
}
func limited(r io.Reader) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if len(b) > MaxBytes {
		return nil, fmt.Errorf("message exceeds %d bytes", MaxBytes)
	}
	return b, e
}
func New(b []byte, credential string) (*Node, error) {
	var cfg Manifest
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e := d.Decode(&cfg); e != nil {
		return nil, e
	}
	if e := d.Decode(new(any)); e != io.EOF {
		return nil, fmt.Errorf("invalid trailing manifest data")
	}
	if cfg.Version != 1 || !id.MatchString(cfg.Instance) || len(cfg.Capabilities) == 0 {
		return nil, fmt.Errorf("expected version 1, an instance ID and explicit capabilities")
	}
	u, e := url.Parse(cfg.Origin)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("origin must be an HTTP(S) origin without credentials, path or query")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return nil, fmt.Errorf("only HTTPS or literal loopback HTTP origins are allowed")
	}
	n := &Node{instance: cfg.Instance, origin: u.Scheme + "://" + u.Host, credential: credential, catalog: map[string]Capability{}, client: &http.Client{Transport: &http.Transport{MaxResponseHeaderBytes: 65536}, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, c := range cfg.Capabilities {
		if len(c.ID) > 128 || !id.MatchString(c.ID) || n.catalog[c.ID].ID != "" || strings.TrimSpace(c.Description) == "" || strings.TrimSpace(c.Version) == "" || strings.TrimSpace(c.Output) == "" || strings.TrimSpace(c.Permission) == "" || c.Effect != "read" || !pathRE.MatchString(c.Path) || c.Properties == nil {
			return nil, fmt.Errorf("invalid, duplicate or non-read capability: %q", c.ID)
		}
		for k, p := range c.Properties {
			if !key.MatchString(k) || (p.Type != "string" && p.Type != "integer" && p.Type != "boolean") {
				return nil, fmt.Errorf("unsupported property %q of %s", k, c.ID)
			}
		}
		seen := map[string]bool{}
		for _, k := range c.Required {
			if _, ok := c.Properties[k]; !ok || seen[k] {
				return nil, fmt.Errorf("invalid required field %q", k)
			}
			seen[k] = true
		}
		n.catalog[c.ID] = c
	}
	return n, nil
}
func (n *Node) Tools() []Tool {
	tools := make([]Tool, 0, len(n.catalog))
	for _, c := range n.catalog {
		schema := map[string]any{"type": "object", "properties": c.Properties, "additionalProperties": false}
		if len(c.Required) > 0 {
			schema["required"] = c.Required
		}
		tools = append(tools, Tool{c.ID, c.Description, schema, map[string]any{"mortise/version": c.Version, "mortise/output": c.Output, "mortise/effect": c.Effect, "mortise/permission": c.Permission}})
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	return tools
}
func (c Capability) query(args json.RawMessage) (url.Values, error) {
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	var values map[string]json.RawMessage
	if e := json.Unmarshal(args, &values); e != nil || values == nil {
		return nil, fmt.Errorf("arguments must be a JSON object")
	}
	for _, k := range c.Required {
		if _, ok := values[k]; !ok {
			return nil, fmt.Errorf("missing field %s", k)
		}
	}
	out := url.Values{}
	for k, raw := range values {
		p, ok := c.Properties[k]
		if !ok {
			return nil, fmt.Errorf("unknown field %q", k)
		}
		if string(raw) == "null" {
			return nil, fmt.Errorf("field %s must be %s", k, p.Type)
		}
		var v any
		switch p.Type {
		case "string":
			v = new(string)
		case "integer":
			v = new(int64)
		case "boolean":
			v = new(bool)
		}
		if e := json.Unmarshal(raw, v); e != nil {
			return nil, fmt.Errorf("field %s must be %s", k, p.Type)
		}
		switch v := v.(type) {
		case *string:
			out.Set(k, *v)
		case *int64:
			out.Set(k, fmt.Sprint(*v))
		case *bool:
			out.Set(k, fmt.Sprint(*v))
		}
	}
	if len(out.Encode()) > 8192 {
		return nil, fmt.Errorf("arguments exceed encoded query limit")
	}
	return out, nil
}
func (n *Node) Call(ctx context.Context, name string, args json.RawMessage) Result {
	r := Result{Instance: n.instance, Capability: name, Status: "failed"}
	fail := func(code, msg, next string) Result { r.Error = &Problem{code, msg, next}; return r }
	c, ok := n.catalog[name]
	if !ok {
		return fail("UNKNOWN_CAPABILITY", "能力未注册。", "重新列出本实例的能力。")
	}
	q, e := c.query(args)
	if e != nil {
		return fail("INVALID_ARGUMENT", e.Error(), "查看能力的 inputSchema 后修改参数。")
	}
	if n.credential == "" {
		return fail("UNAUTHORIZED", "未提供调用方身份。", "为当前实例配置调用方令牌。")
	}
	dest := n.origin + c.Path
	if len(q) > 0 {
		dest += "?" + q.Encode()
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, dest, nil)
	if e != nil {
		return fail("INVALID_ROUTE", "能力路由无效。", "联系实例维护者检查配置。")
	}
	req.Header.Set("Authorization", "Bearer "+n.credential)
	req.Header.Set("Accept", "application/json")
	resp, e := n.client.Do(req)
	if e != nil {
		return fail("UPSTREAM_UNAVAILABLE", "未取得服务响应。", "检查目标实例是否在线，再重试只读查询。")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 401:
		return fail("UNAUTHORIZED", "服务未接受调用方身份。", "检查令牌是否有效。")
	case 403:
		return fail("FORBIDDEN", "服务拒绝本次调用。", "向实例所有者核对权限，不要重试写入。")
	case 404:
		return fail("NOT_FOUND", "目标资源或能力路由不存在。", "检查目标 ID 或实例配置。")
	}
	if resp.StatusCode != http.StatusOK {
		return fail("UPSTREAM_ERROR", fmt.Sprintf("服务返回 HTTP %d。", resp.StatusCode), "检查目标服务状态。")
	}
	data, e := limited(resp.Body)
	if e != nil || !json.Valid(data) {
		return fail("INVALID_RESPONSE", "服务没有返回有效、大小受限的 JSON。", "核对服务的返回协议。")
	}
	// Transport success does not imply business success. The service owns its receipt.
	var receipt struct {
		Status      string          `json:"status"`
		Data        json.RawMessage `json:"data"`
		Error       *Problem        `json:"error"`
		OperationID string          `json:"operationId"`
	}
	invalid := func() Result {
		return fail("INVALID_RECEIPT", "返回内容缺少有效的业务状态或凭据。", "检查能力的返回协议。")
	}
	if json.Unmarshal(data, &receipt) != nil {
		return invalid()
	}
	switch receipt.Status {
	case "succeeded":
		if len(receipt.Data) == 0 || string(receipt.Data) == "null" || receipt.Error != nil {
			return invalid()
		}
	case "pending":
		if strings.TrimSpace(receipt.OperationID) == "" || receipt.Error != nil {
			return invalid()
		}
	case "failed", "unknown":
		if receipt.Error == nil || receipt.Error.Code == "" || receipt.Error.Message == "" || receipt.Error.Next == "" {
			return invalid()
		}
	default:
		return invalid()
	}
	r.Status = receipt.Status
	r.Data = receipt.Data
	r.Error = receipt.Error
	r.OperationID = receipt.OperationID
	return r
}
