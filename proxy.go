// proxy.go — local proxy that lets smol reuse a Codex CLI (ChatGPT subscription) login.
//
// Reads OAuth tokens from ~/.codex/auth.json on every request (so refreshes by the
// Codex CLI are picked up), forwards to the ChatGPT Codex backend, and collapses the
// backend's mandatory SSE stream into the single JSON response smol expects.
//
//	go run proxy.go            # listens on 127.0.0.1:8787
//	go run smol.go http://127.0.0.1:8787/v1/responses
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const upstream = "https://chatgpt.com/backend-api/codex/responses"

func main() {
	addr := "127.0.0.1:8787"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}
	http.HandleFunc("/v1/responses", handle)
	fmt.Println("smol codex proxy: http://" + addr + "/v1/responses")
	log.Fatal(http.ListenAndServe(addr, nil))
}

func handle(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	input, _ := body["input"].([]any)
	tools, _ := body["tools"].([]any)
	log.Printf("request: %d input items, %d tools", len(input), len(tools))

	// The ChatGPT backend requires streaming and rejects stored responses.
	body["stream"] = true
	body["store"] = false
	if _, ok := body["instructions"]; !ok {
		body["instructions"] = ""
	}

	home, _ := os.UserHomeDir()
	raw, err := os.ReadFile(filepath.Join(home, ".codex", "auth.json"))
	if err != nil {
		http.Error(w, "cannot read ~/.codex/auth.json — run `codex login`: "+err.Error(), 500)
		return
	}
	var auth struct {
		Tokens struct {
			AccessToken string `json:"access_token"`
			AccountID   string `json:"account_id"`
		} `json:"tokens"`
	}
	if json.Unmarshal(raw, &auth) != nil || auth.Tokens.AccessToken == "" {
		http.Error(w, "no ChatGPT tokens in ~/.codex/auth.json — run `codex login`", 500)
		return
	}

	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", upstream, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+auth.Tokens.AccessToken)
	req.Header.Set("chatgpt-account-id", auth.Tokens.AccountID)
	req.Header.Set("OpenAI-Beta", "responses=experimental")
	req.Header.Set("originator", "codex_cli_rs")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		slurp, _ := io.ReadAll(resp.Body)
		log.Printf("upstream %d: %s", resp.StatusCode, slurp)
		http.Error(w, string(slurp), resp.StatusCode)
		return
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<26) // completed events carry a whole response on one line
	var items []any // the backend streams output items as events; response.completed has "output":[]
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		var ev map[string]any
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		switch ev["type"] {
		case "response.output_item.done":
			items = append(items, ev["item"])
		case "response.completed":
			final := ev["response"].(map[string]any)
			if out, _ := final["output"].([]any); len(out) == 0 {
				final["output"] = items
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(final)
			return
		case "response.failed", "error":
			log.Printf("upstream event: %s", line)
			http.Error(w, line, 502)
			return
		}
	}
	http.Error(w, "stream ended without response.completed", 502)
}
