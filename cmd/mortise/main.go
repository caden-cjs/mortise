// Command mortise projects one explicit capability registry onto CLI and MCP.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/caden-cjs/mortise/capability"
	"io"
	"os"
)

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }
func run(args []string, in io.Reader, out, diag io.Writer) int {
	flags := flag.NewFlagSet("mortise", flag.ContinueOnError)
	flags.SetOutput(diag)
	config := flags.String("config", "mortise.json", "trusted local capability manifest")
	if e := flags.Parse(args); e != nil {
		return 2
	}
	a := flags.Args()
	if len(a) == 0 {
		fmt.Fprintln(diag, "usage: mortise [-config file] list | describe ID | call ID [JSON] | mcp | discover [--web]")
		return 2
	}
	if a[0] == "discover" {
		return runDiscovery(a, out, diag)
	}
	node, e := capability.Load(*config, os.Getenv("MORTISE_TOKEN"))
	if e != nil {
		fmt.Fprintln(diag, e)
		return 2
	}
	emit := json.NewEncoder(out)
	switch a[0] {
	case "list":
		if len(a) == 1 {
			if emit.Encode(node.Tools()) != nil {
				return 1
			}
			return 0
		}
	case "describe":
		if len(a) == 2 {
			for _, t := range node.Tools() {
				if t.Name == a[1] {
					if emit.Encode(t) != nil {
						return 1
					}
					return 0
				}
			}
			fmt.Fprintln(diag, "unknown capability")
			return 2
		}
	case "call":
		if len(a) == 2 || len(a) == 3 {
			var raw json.RawMessage
			if len(a) == 3 {
				raw = json.RawMessage(a[2])
			}
			r := node.Call(context.Background(), a[1], raw)
			if emit.Encode(r) != nil || r.Error != nil {
				return 1
			}
			return 0
		}
	case "mcp":
		if len(a) == 1 {
			if e := serve(node, in, out); e != nil {
				fmt.Fprintln(diag, e)
				return 1
			}
			return 0
		}
	}
	fmt.Fprintln(diag, "invalid command or arguments")
	return 2
}

const protocol = "2025-06-18"

type request struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func serve(n *capability.Node, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), capability.MaxBytes)
	enc := json.NewEncoder(out)
	initialized, ready := false, false
	for scanner.Scan() {
		line := scanner.Bytes()
		var req request
		var result any
		var fault *rpcError
		if !json.Valid(line) {
			fault = &rpcError{-32700, "invalid JSON"}
		} else if e := json.Unmarshal(line, &req); e != nil || req.Version != "2.0" || req.Method == "" {
			fault = &rpcError{-32600, "invalid request"}
		}
		if fault == nil && req.ID == nil {
			if req.Method == "notifications/initialized" && initialized {
				ready = true
			}
			continue
		}
		if fault == nil && (len(req.ID) == 0 || (req.ID[0] != '"' && (req.ID[0] < '0' || req.ID[0] > '9') && req.ID[0] != '-')) {
			req.ID = nil
			fault = &rpcError{-32600, "invalid request id"}
		}
		if fault == nil {
			switch {
			case req.Method == "initialize":
				var p struct {
					ProtocolVersion string `json:"protocolVersion"`
				}
				if initialized || json.Unmarshal(req.Params, &p) != nil || p.ProtocolVersion == "" {
					fault = &rpcError{-32602, "invalid or duplicate initialization"}
					break
				}
				initialized = true
				result = map[string]any{"protocolVersion": protocol, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "mortise", "version": "0.1.0"}}
			case req.Method == "ping":
				result = map[string]any{}
			case !ready:
				fault = &rpcError{-32002, "initialize session first"}
			case req.Method == "tools/list":
				result = map[string]any{"tools": n.Tools()}
			case req.Method == "tools/call":
				var p struct {
					Name      string          `json:"name"`
					Arguments json.RawMessage `json:"arguments"`
				}
				if json.Unmarshal(req.Params, &p) != nil || p.Name == "" {
					fault = &rpcError{-32602, "expected a tool name"}
					break
				}
				r := n.Call(context.Background(), p.Name, p.Arguments)
				if r.Error != nil && r.Error.Code == "UNKNOWN_CAPABILITY" {
					fault = &rpcError{-32602, "unknown tool"}
					break
				}
				blob, e := json.Marshal(r)
				if e != nil {
					return e
				}
				result = map[string]any{"content": []any{map[string]any{"type": "text", "text": string(blob)}}, "structuredContent": r, "isError": r.Error != nil}
			default:
				fault = &rpcError{-32601, "method not found"}
			}
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if fault != nil {
			reply["error"] = fault
		} else {
			reply["result"] = result
		}
		if e := enc.Encode(reply); e != nil {
			return e
		}
	}
	return scanner.Err()
}
