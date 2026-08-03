# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

`smol` is a deliberately minimal AI agent: a single Go file ([smol.go](smol.go), ~75 dense lines) with no third-party dependencies, no go.mod, no tests, and no system prompt. Minimalism is the point — understandability in an afternoon, few tokens, stdlib only. Any change must preserve that philosophy; resist adding dependencies, files, or abstraction.

The code in [readme.md](readme.md) is a duplicate of `smol.go` — keep the two in sync when editing either.

## Run

Requires Go 1.24+ (uses `crypto/rand.Text()`). There is no build/lint/test tooling; run directly:

```sh
go run smol.go http://127.0.0.1:8787/v1/responses
```

The single argument is the URL of an OpenAI Responses API–compatible endpoint. `smol` sends no credentials — auth/API keys are expected to be handled outside the process (e.g. a local proxy). Prompts are entered at `>`; Ctrl-D exits.

[proxy.go](proxy.go) is such a proxy for a Codex CLI (ChatGPT subscription) login: it reads OAuth tokens from `~/.codex/auth.json` per request, forwards to `https://chatgpt.com/backend-api/codex/responses`, and collapses the backend's mandatory SSE stream into the plain JSON response `smol` expects (assembling `output` from `response.output_item.done` events, since the backend's `response.completed` carries an empty `output`). Run `go run proxy.go`, then point `smol` at `http://127.0.0.1:8787/v1/responses`.

## How smol.go works

The core is a recursive `agent(outbox, inbox, id, history, levels)` function (`id` is the agent name — `agnt` at the top level, `{parent}_{n}` for the n-th fork; `levels` is the remaining subagent-fork budget, 2 at the top level); `user(outbox, inbox)` owns all terminal IO — it feeds stdin into its outbox and prints whatever arrives on its inbox — and `main` just cross-wires the two coroutines: the user's outbox is the top-level agent's inbox and vice versa. The inbox is the agent's single message source: external input and finished sub-agents' answers both arrive there as plain strings, wrapped into user-message maps as they are appended to history, one turn per message. Each source signals completion by closing its own channel; when the agent forks, it re-chains `inbox = merge2(inbox, subAns)` (a fan-in whose output closes when both inputs closed), so the current inbox closes exactly when user input and all forks are done — which is why the receive loop re-reads `inbox` each iteration instead of `range`-ing it, and the agent exits on inbox close. `user` reads line by line at a terminal (prompting `> `, closing on Ctrl-D); with piped/redirected stdin it sends the *entire* input as one message and closes immediately, so batch runs exit as soon as all turns and forks finish. A fork's inbox is just a buffered channel pre-loaded with its message and already closed. Inner loop per turn:

1. POST the full history to the endpoint with model `gpt-5.6-sol`, a shared `prompt_cache_key`, and the custom tool `sh` — plus `subagent` when `levels > 0`.
2. Append the response's `output` items to history; every `message` item's content blocks are iterated by type and both `output_text` and `refusal` texts are sent to the outbox as they arrive (so commentary alongside tool calls streams out, not just final replies).
3. For each `sh` tool call, run its input via `/bin/sh -c` locally and append a `custom_tool_call_output` (exit code + combined output). For each `subagent` call, spawn `agent()` as a goroutine at `levels-1` with `slices.Clone` of the pre-turn history (snapshotted before this turn's output was appended, so forks never see unanswered tool calls) and the tool input pre-loaded in its inbox; the tool output resolves immediately as `subagent {parent}_{n} running and will answer as user when finishes`. A wrapper goroutine drains the fork's outbox (all its texts joined with `\n` form the answer) and delivers `subagent {parent}_{n} answered:\n…` on its own channel — merged into the parent's inbox chain — triggering a new turn.
4. If no tool calls occurred, the turn ends (nothing extra is sent — step 2 already emitted the reply's text).

Deliberate design choices (not omissions): no system prompt, no permission gating on shell commands (isolation is delegated to the environment it runs in), errors mostly ignored, history never trimmed. The code is intentionally dense and NOT gofmt-formatted: single-space indent, one-line semicolon-joined statements, no comments, single-letter names (`u` url, `k` cache key, `h` history, `r` response, `x` reply, `o` output items, `m` item, `c` called-tool flag, `p`/`q` command/output, `hs` history snapshot, `l` levels, `n` fork counter, `d` tool result, `sa` subagent answer channel). Match that style when editing; no new abstractions, files, or dependencies.
