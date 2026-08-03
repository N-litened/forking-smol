package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
)

type M = map[string]any

var (
	url      = os.Args[1]
	cacheKey = rand.Text()
)

// ok returns v discarding the error (cf. Rust's Result::ok) — for calls whose
// errors smol ignores anyway.
func ok[T any](v T, _ error) T { return v }

// user owns all terminal IO: it feeds stdin into its outbox — line by line at
// a terminal, or the entire input as one message when piped, closing at end of
// input — and prints whatever arrives on its inbox, keeping a `> ` prompt on
// screen (erased with \r before each print, redrawn after) while interactive.
func user(outbox chan<- string, inbox <-chan string) {
	tty := ok(os.Stdin.Stat()).Mode()&os.ModeCharDevice != 0
	go func() {
		defer close(outbox)
		if !tty {
			if b := ok(io.ReadAll(os.Stdin)); len(bytes.TrimSpace(b)) > 0 {
				outbox <- string(b)
			}
			return
		}
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			if len(bytes.TrimSpace(in.Bytes())) > 0 {
				outbox <- in.Text()
			}
		}
	}()
	if tty {
		fmt.Print("> ")
	}
	for text := range inbox {
		if tty {
			fmt.Print("\r\033[K") // erase the pending prompt line
		}
		fmt.Println(text)
		if tty {
			fmt.Print("> ")
		}
	}
}

// merge2 fans two channels into one; the result closes when both inputs closed.
func merge2(a, b <-chan string) <-chan string {
	out := make(chan string)
	go func() {
		defer close(out)
		for a != nil || b != nil {
			select {
			case v, ok := <-a:
				if !ok {
					a = nil
					continue
				}
				out <- v
			case v, ok := <-b:
				if !ok {
					b = nil
					continue
				}
				out <- v
			}
		}
	}()
	return out
}

func agent(outbox chan<- string, inbox <-chan string, id string, history []any, levels int) {
	defer close(outbox)

	subID := 0
	tools := []M{{"type": "custom", "name": "sh"}}
	if levels > 0 {
		tools = append(tools, M{"type": "custom", "name": "subagent",
			"description": "Fork this conversation into a sub-agent that shares your history. Input is a message for it. Resolves immediately with a subagent id; the answer arrives later as a user message."})
	}

	// turn runs the agent loop until a reply arrives with no tool calls,
	// sending every user-facing message item to the outbox along the way.
	turn := func() {
		for {
			resp := ok(http.Post(url, "application/json", bytes.NewReader(ok(json.Marshal(M{
				"model":            "gpt-5.6-sol",
				"input":            history,
				"prompt_cache_key": cacheKey,
				"tools":            tools,
			})))))
			var reply M
			json.NewDecoder(resp.Body).Decode(&reply)
			resp.Body.Close()

			output := reply["output"].([]any)
			historySnapshot := history // pre-turn: forks must not see this turn's unanswered tool calls
			history = append(history, output...)

			calledTool := false
			for _, v := range output {
				item := v.(M)
				if item["type"] == "message" {
					for _, c := range item["content"].([]any) {
						switch block := c.(M); block["type"] {
						case "output_text":
							outbox <- block["text"].(string)
						case "refusal":
							outbox <- block["refusal"].(string)
						}
					}
					continue
				}
				if item["type"] != "custom_tool_call" {
					continue
				}
				calledTool = true
				result := ""
				if item["name"] == "subagent" {
					subID++
					sid := fmt.Sprintf("%s_%d", id, subID)
					sub := make(chan string, 1)
					sub <- item["input"].(string)
					close(sub)
					res := make(chan string)
					go agent(res, sub, sid, slices.Clone(historySnapshot), levels-1)
					subAns := make(chan string)
					go func() {
						defer close(subAns)
						var texts []string
						for text := range res {
							texts = append(texts, text)
						}
						subAns <- fmt.Sprintf("subagent %s answered:\n%s", sid, strings.Join(texts, "\n\n"))
					}()
					// Chain the fork's answer into the inbox; the merged inbox
					// closes only when user input and every fork are done.
					inbox = merge2(inbox, subAns)
					result = "subagent running with id " + sid
				} else {
					cmd := exec.Command("/bin/sh", "-c", item["input"].(string))
					cmdOut := ok(cmd.CombinedOutput())
					result = fmt.Sprintf("exit %d\n%s", cmd.ProcessState.ExitCode(), cmdOut)
				}
				history = append(history, M{
					"type":    "custom_tool_call_output",
					"call_id": item["call_id"],
					"output":  result,
				})
			}
			if !calledTool {
				return
			}
		}
	}

	// Not a range: turn() re-chains inbox via merge2, so re-read it each receive.
	for {
		msg, more := <-inbox
		if !more {
			return
		}
		history = append(history, M{"role": "user", "content": msg})
		turn()
	}
}

func main() {
	// Cross-wired: user input is the agent's inbox, user output its outbox.
	input, output := make(chan string), make(chan string)
	go agent(output, input, "agnt", []any{}, 2)
	user(input, output)
}
