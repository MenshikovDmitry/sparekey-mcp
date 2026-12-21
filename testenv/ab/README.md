# Agent A/B test for http_get

Checks whether a tool change helps agents: the same tasks, run by fresh agents against the old and the new sparekey, then compare calls, output size and correct answers. Used for `select`/`where` (0.10).

1. `python3 fleet_api.py` (fake fleet API on :19000, 300 devices, 400 alerts, no API spec).
2. Run the old and the new sparekey; add a service `fleet` (auth none, base URL with the machine's LAN IP, not localhost; `max_resp_kb` 512), allow `GET /**`, make a key.
3. Per task and variant, start a fresh agent with the prompt in `tasks.md`. With native MCP tools (for example `claude -p --model haiku` with the server in its MCP config) or through `mcpcall.py` (`AB_URL`, `AB_KEY`, `AB_LOG`).
4. Count calls and output chars from `AB_LOG` or the sparekey audit log; check answers against `tasks.md`.
