<p align="center">
  <img src="https://smolenv.com/smol-sand-a.webp" width="350" height="146" alt="smol agents in a sandbox">
</p>

# smol

smol is an agent.

smol is smol.

smol is so smol you can understand it in an afternoon.

smol is fewer tokens.

smol is fewer dependencies.

smol is easy to adapt.

```go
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
```

## Run

Pass URL of an endpoint that is compatible with the OpenAI Responses API

```sh
go run smol.go http://127.0.0.1:8787/v1/responses
```

- Enter prompts at `>`
- History persists
- Shell calls run locally
- Ctrl-D exits

Optional quality of life: rlwrap for line editing and persistent history

```sh
rlwrap -H ~/.smol_history go run smol.go http://127.0.0.1:8787/v1/responses
```

`smol` does not add credentials to requests.

Run `smol` in an appropriate environment that has access to an API endpoint `smol` can reach

e.g. you can run a small proxy that handles your API key or ChatGPT/Codex session and forwards the requests

## FAQ

Paste the `smol` implementation into your favorite agent and ask away.

> this is `smol`, a minimal agent implementation.

Here are some prompts to get you going.

> What does smol do from a high level point of view?

> What makes this interesting?

> What is the advantage of a minimal agent like `smol` that has no 3rd party dependencies?
> How does this compare to Pi, OpenCode, Codex, Hermes, Claude Code?

> Why is it a bit counter-intuitive but actually a good idea that `smol` by default has no system prompt and only one tool?
> Why is the context window precious?
> Compare the system prompts and other context injections of Pi, OpenCode, Codex, Hermes, Claude Code to what `smol` does.

> Why does it make sense to outsource access rights, credentials, available tools and so on to the env instead of handling it in the agent process?

> Compare `smol` with Pi, OpenCode, Codex, Hermes, Claude Code and highlight key pros and cons.
> Audit the code of all of them and tell me how confident you are that you found all potential issues of `smol` vs the other agent implementations?

> I would like to run `smol` in its own environment (e.g. an ubuntu 26.04 docker image) in a way that `smol` does not need access to the OpenAI credentials
> Can you help me create a minimal standard-library-only proxy that handles my OpenAI API or a ChatGPT/Codex session key and is outside of the agent environemt?
> Walk me through this step by step so I can understand the why and how and trade-offs.

> Set up a virtual environment to benchmark `smol` using GPT 5.6 Sol medium compared to other harnesses like Pi, OpenCode, Codex, Hermes, Claude Code.
> Use an ubuntu 26.04 server image, give the vm test environment access to an endpoint that proxies to an OpenAI Responses compatible endpoint.
> Use the proxy to log traces of requests and responses so we can later analyze tokens usage, token caching, number of requests, number of tool calls
> as well as system prompts, context that was injected and helps us better understand what happened.
> I'm also interested in wall clock time and a hand-ful of agentic tasks so I can compare the harnesses in a fair way.
> Let's discuss what kind of tasks we want to bench and how we can grade them.
> Let's discuss how many runs each harness should do per task so we are confident about the results.
> Let's do this step by step so we don't waste a lot of tokens for harness bench runs before we are confident the setup works and is fair for each harness.
> Come up with an easy to use review ui that has summary tables across various dimensions but also ability to drill down and view every trace
> and easily compare traces of runs side by side. We can do all of this without any npm packages. HTML and Vanilla JS is good. Python and Go are good. Stdlib is good.

> Explain `smol.go` line by line and highlight all potential problems you can identify.
> How can we make it more robust while keeping it simple?

> Give me a few feature ideas that we could add to smol.go while staying with the existing philosophy of minimalism and stdlib-only.

Requires Go 1.24+.
