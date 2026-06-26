// Package steward: MCP (Model Context Protocol) STDIO client.
//
// Implements a minimal MCP client that communicates with an MCP-compliant
// tool server over stdin/stdout using JSON-RPC 2.0 framing. This enables
// the steward AI to call external tools registered via MCP servers.
package steward

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os/exec"
	"sync"
	"time"
)

// MCPClient manages a single MCP server connection over STDIO.
type MCPClient struct {
	mu       sync.Mutex
	name     string
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   *bufio.Scanner
	running  bool
	reqID    int64
	pending  map[int64]chan jsonrpcResponse
	closeCh  chan struct{}
}

// jsonrpcRequest represents a JSON-RPC 2.0 request.
type jsonrpcRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      int64       `json:"id"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

// jsonrpcResponse represents a JSON-RPC 2.0 response.
type jsonrpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *jsonrpcError   `json:"error,omitempty"`
}

type jsonrpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// MCPToolInfo describes a tool exposed by the MCP server.
type MCPToolInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema map[string]interface{} `json:"inputSchema,omitempty"`
}

// NewMCPClient creates an MCP client but does not start the server yet.
func NewMCPClient(name string) *MCPClient {
	return &MCPClient{
		name:    name,
		pending: make(map[int64]chan jsonrpcResponse),
		closeCh: make(chan struct{}),
	}
}

// Start launches the MCP server process and initializes the connection.
// command is the executable path; args are the CLI arguments.
func (c *MCPClient) Start(command string, args ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.running {
		return fmt.Errorf("MCP client %s already running", c.name)
	}

	c.cmd = exec.Command(command, args...)

	stdinPipe, err := c.cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("stdin pipe: %w", err)
	}
	stdoutPipe, err := c.cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("stdout pipe: %w", err)
	}

	if err := c.cmd.Start(); err != nil {
		return fmt.Errorf("start MCP server: %w", err)
	}

	c.stdin = stdinPipe
	c.stdout = bufio.NewScanner(stdoutPipe)
	c.stdout.Buffer(make([]byte, 0, 1<<20), 1<<20) // 1MB max message
	c.running = true

	// Read goroutine
	go c.readLoop()

	// Initialize MCP
	if _, err := c.call("initialize", map[string]interface{}{
		"protocolVersion": "2024-11-05",
		"clientInfo": map[string]string{
			"name":    "sovexis-steward",
			"version": "0.1.0",
		},
	}); err != nil {
		c.Stop()
		return fmt.Errorf("MCP initialize: %w", err)
	}

	log.Printf("[MCP] client %s started (cmd=%s)", c.name, command)
	return nil
}

// ListTools calls tools/list and returns registered tools.
func (c *MCPClient) ListTools() ([]MCPToolInfo, error) {
	result, err := c.call("tools/list", nil)
	if err != nil {
		return nil, err
	}
	var wrapper struct {
		Tools []MCPToolInfo `json:"tools"`
	}
	if err := json.Unmarshal(result, &wrapper); err != nil {
		return nil, fmt.Errorf("parse tools/list: %w", err)
	}
	return wrapper.Tools, nil
}

// CallTool invokes a named tool with the given arguments.
func (c *MCPClient) CallTool(toolName string, args map[string]interface{}) (json.RawMessage, error) {
	return c.call("tools/call", map[string]interface{}{
		"name":      toolName,
		"arguments": args,
	})
}

func (c *MCPClient) call(method string, params interface{}) (json.RawMessage, error) {
	c.mu.Lock()
	c.reqID++
	id := c.reqID
	ch := make(chan jsonrpcResponse, 1)
	c.pending[id] = ch
	req := jsonrpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	data = append(data, '\n')

	if _, err := c.stdin.Write(data); err != nil {
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("write MCP request: %w", err)
	}
	c.mu.Unlock()

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return nil, fmt.Errorf("MCP error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	case <-time.After(30 * time.Second):
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("MCP call %s timed out", method)
	}
}

func (c *MCPClient) readLoop() {
	for c.stdout.Scan() {
		line := c.stdout.Bytes()
		if len(line) == 0 {
			continue
		}
		var resp jsonrpcResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			log.Printf("[MCP] parse response: %v", err)
			continue
		}
		c.mu.Lock()
		ch, ok := c.pending[resp.ID]
		if ok {
			delete(c.pending, resp.ID)
			c.mu.Unlock()
			ch <- resp
		} else {
			c.mu.Unlock()
		}
	}
}

// Stop terminates the MCP server process.
func (c *MCPClient) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()

	close(c.closeCh)
	c.running = false

	if c.stdin != nil {
		c.stdin.Close()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		c.cmd.Process.Kill()
		c.cmd.Wait()
	}
	log.Printf("[MCP] client %s stopped", c.name)
}

// IsRunning returns whether the client is connected.
func (c *MCPClient) IsRunning() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running
}

// Name returns the client's name.
func (c *MCPClient) Name() string {
	return c.name
}
