# DXH Work tools

The model calls the workspace tools directly. It can list, search, read, write
and edit files, update the plan, ask the user a question and run Python.
Installed skills add `read_skill`. Configured integrations add `run_cli`,
`web_search` and/or `call_http`. See [the example configuration](work.example.json).

## Reading and calculating

A complete read includes a `result_id`. For a JSON array, `returned_items`
counts all the entries in the response even when the preview ends inside the
first entry. For an HTTP object with `rows_field` configured, the count refers
to that field. On paginated endpoints it counts just the returned page.

For example, after a read returns `result_id=r_example` with an array of
records, the model can call `python` with these arguments.

```json
{"result_ids":["r_example"],"code":"print(sum(row['units'] for row in data[0]))"}
```

The input list `data` follows the order of `result_ids`. JSON becomes Python
values and plain text remains a string. Python can calculate without inputs
too. Each invocation gets a fresh Monty sandbox with a limited standard library.
Use `print()` to return a summary. Variables last for one script.

## Reading from Python

Use the native tools for a simple lookup. When one read determines the next,
the same tools are available through a small `dxh` object inside Python.
For example, with a read-only inventory integration, a script can look up
an item selected from a list.

```python
items = dxh.run_cli("inventory", ["list"])
if items:
    item = dxh.run_cli("inventory", ["get", str(items[0]["id"])])
    print(item["units"])
```

| Method | Reads |
| --- | --- |
| `dxh.read_file(path)` | A complete file in the project workspace |
| `dxh.run_cli(integration, args)` | A configured command listed in `read_only_subcommands` |
| `dxh.call_http(integration, endpoint, params=None)` | A configured GET or read-only POST endpoint |
| `dxh.web_search(query, **options)` | Public search with the configured provider |

These methods return JSON as Python values and other text as strings. Each
read checks current permissions. Only `dxh.read_file` is available in Ask
mode. For an external read that needs approval, call the native tool directly
and pass the returned `result_id` to Python. Python cannot perform writes,
approve requests, or access the operating system or network directly.

## Limits

- `read_file` without a line range captures a complete text file up to 2 MiB.
  A line range is for viewing only.
- An explicitly read-only CLI command (`read_only_subcommands`), a GET or a
  read-only POST can provide a result up to 4 MiB. Confirmed actions do not
  produce Python inputs. The server redacts configured secrets before capture.
- Chat history keeps the first 8 KiB of a captured native result. Full inputs stay
  in memory for the current turn only, up to 8 MiB and 64 results. Changes
  to the integration catalog invalidate its prior inputs. Oversized responses
  provide neither a count nor a Python input. Request a smaller page.
- Python can make up to eight reads per script and 24 per turn. Values fetched
  inside a script stay in that script. Each calculation has a 16 KiB script
  limit, a 16 MiB Python memory budget, a five-second compute budget and a
  16 KiB print limit. The whole invocation, including reads, has 45 seconds.

## Public web search

The `web-search` integration's read-only `search` endpoint with a `query`
parameter becomes `web_search`. The example uses Tavily. Configure
`TAVILY_API_KEY` in the server environment and keep it out of the config file.
Work sends only declared parameters through the normal HTTP integration.
Queries go to the search provider. Keep confidential information out of them.
The generic `call_http` tool appears when another endpoint is configured.

## Upgrading Work

Work has one set of native tools. Remove the old `harness` field, `--harness`
flag and `DXH_WORK_HARNESS` setting before restarting. Remove `retryable_4xx`
from HTTP endpoint definitions in the config. Run `dxh work check --config work.json`
to validate the settings.

Review approval rules when moving from staged commits to direct tool calls.
List sensitive commands under `confirm_subcommands` and set `confirm` on
sensitive HTTP endpoints. These require explicit approval even in Auto mode.
Existing chats remain on disk. The model skips unavailable tools and their
results when resuming a chat.
