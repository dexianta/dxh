# DXH Work tools

Work has one tool for reading and calculating, `python`. It also offers
`write_file`, `edit_file`, `update_steps` and `ask_user`. Configured actions
can add `run_cli` and `call_http`. See the [example configuration](work.example.json).

## Coordinating reads

Write a Python function body in the `code` argument. The sandbox starts
fresh for each call. The `dxh` object gives access to this workspace and
its configured integrations. `help()` shows the available methods and
`help(dxh.read_file)` describes one. A tool call can include a short `label`
to show in the activity log and the list of saved results.

For example, the following script reads a project file, looks up the
selected item with a configured CLI and passes its ID to an HTTP endpoint.

```python
request = dxh.read_file("request.json")
order = dxh.run_cli("orders", ["lookup", request["name"]])
progress = dxh.call_http("delivery", "status", {"id": order["id"]})
return {"order": order["id"], "remaining": order["units"] - progress["sent"]}
```

| SDK method | Result |
| --- | --- |
| `dxh.list_files(path="", max_depth=3)` | A dictionary containing `entries` with `path`, `is_dir`, `size` and a separate `truncated` flag |
| `dxh.search_files(query, path="")` | A dictionary containing `matches` with `path`, `line`, `text` and a separate `truncated` flag. This searches small text files. |
| `dxh.read_file(path, start_line=0, end_line=0)` | A JSON value or text. An optional 1-based inclusive range returns numbered text. |
| `dxh.read_skill(name, file="")` | The guide for an installed skill or one of its reference files |
| `dxh.run_cli(integration, args)` | A JSON value or text. Pass a list of argument strings without the executable name. |
| `dxh.call_http(integration, endpoint, params=None)` | A JSON value or text from a configured read endpoint |
| `dxh.web_search(query, **options)` | The configured public search response |
| `dxh.results()` | Recent saved results with `id`, `label`, `bytes` and `created_at`, newest first |
| `dxh.result(id)` | The original value for a result ID |

Only available methods appear in the tool description. Read the attached
skill for an integration before first use. Check pagination and coverage
before reporting a total. A `returned_items` count includes only the array
in the response, or the configured HTTP `rows_field`.

## Keeping results

- A read returns its value immediately to Python. The model also sees a
  short receipt with an `r_` ID. Small reads (up to 4 MiB) stay in turn memory
  and all thread reads (up to 16 MiB each, 64 MiB LRU per thread) spill to a
  private per-thread scratch folder under `sessions/<session-id>/` (hidden from
  project files). Follow-up scripts and turns in the same thread can call
  `dxh.result(id)` without re-downloading or holding large blobs in RAM.
- Use `print()` for observations. Printed text and result previews become
  part of chat history. Keep sensitive data out of both.
- An explicit `return` of a JSON value other than `None` saves a snapshot
  under an `e_` ID. Save a small summary with the inputs and dates needed
  for follow-up questions. Use the same ID after a restart.

```python
recent = dxh.results()
if recent:
    print(dxh.result(recent[0]["id"]))
```

The user's Work database keeps up to eight snapshots per chat, each up to
1 MiB. The saved value is linked to its tool message and removed when
that message is deleted. Listing and reloading require the same chat,
workspace and integration configuration. A configuration or account change
can make old snapshots unavailable. Chat text and previews follow the normal
message history lifecycle. A snapshot holds whatever the script returned,
including any constants it used. Work does not independently verify those
values. Read the source again for current data.

## Access and limits

The sandbox has a limited standard library and no direct filesystem or
network access. Each SDK read uses the server's workspace or integration
checks. In Ask mode an external read waits for approval. A denied read
stops the script. Python cannot approve or perform actions.

CLI reads use `read_only_subcommands` or the CLI help and version flags.
HTTP reads use GET or an explicitly read-only POST. Use the native action
tools for other commands, changes and endpoints configured to require
confirmation. A direct attempt to call a read through an action tool fails.

Admins choose how each CLI command runs. In Auto mode, Work runs commands
in `allow_subcommands` immediately. The starter configuration puts document
creation here. Ask mode still prompts. Commands in `confirm_subcommands`
always require approval, even in Auto. Keep sensitive operations such as
publishing, sharing and deleting there. Work blocks unlisted actions.

For an existing CLI, open **Skills → Edit → Automatic actions**. Check the
commands you want to preapprove and save. This moves the selected commands
from `confirm_subcommands` to `allow_subcommands` for everyone on the server.
Leave **Run setup script on save** unchecked. To require approval again,
uncheck a command and save. If both lists contain the same command,
confirmation takes priority.

The `web-search` integration's read-only `search` endpoint with a `query`
parameter becomes `dxh.web_search`. The example uses Tavily. Configure
`TAVILY_API_KEY` in the server environment. Queries go to the search provider.
Keep confidential and personal information out of searches.

A complete file read is limited to 2 MiB. A line range can preview complete
lines within the first 2 MiB of a larger file. Integration responses over
16 MiB fail. Request a smaller page. Small reads (up to 4 MiB) cache in turn
memory (up to 8 MiB / 64 reads) while larger reads spill directly to the
thread's private disk cache (up to 64 MiB / 64 reads per thread, auto-pruned
after 7 days). A script can make up to eight SDK calls, with 24 per turn. Each
script has a 16 KiB code limit, 96 MiB transient Python memory budget (freed
when the script finishes), 10-second compute budget and 45-second deadline
including reads. Work shows the first 16 KiB of printed output and the first
8 KiB of a saved result. Longer previews are marked as clipped. The script
still finishes and can use the full inputs. Reload the ID for the full result.

## Upgrading Work

Remove the old `harness` field, `--harness` flag and `DXH_WORK_HARNESS` setting
before restarting. Remove `retryable_4xx` from HTTP endpoint definitions.
Run `dxh work check --config work.json` to validate the settings.

Review approval rules when moving from staged commits to direct tool calls.
Put read commands in `read_only_subcommands`. List sensitive commands under
`confirm_subcommands` and set `confirm` on sensitive HTTP endpoints. These
require explicit approval even in Auto mode. Existing chats remain on disk.
The model skips unavailable tools and their results when resuming a chat.
