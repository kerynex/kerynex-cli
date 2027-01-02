<p align="center">
  <img src=".github/kerynex.svg" width="88" height="88" alt="Kerynex">
</p>

<h1 align="center">Kerynex CLI</h1>

<p align="center">Sign in and chat from the terminal. Switch between accounts and keep local test sessions separate from remote servers.</p>

<p align="center"><a href="README.md">简体中文</a> · English</p>

[Quick start](#quick-start) · [Connect to a server](#connect-to-a-server) · [Repository guide](#repository-guide) · [Contributing](CONTRIBUTING.md)

## Quick start

**Toolchain** · Go 1.26.2+

Dependency versions are pinned in `go.mod`. To develop against sibling checkouts, create a local workspace here. If it already exists, run only the relevant `go work edit` commands. Keep workspace files untracked.

```sh
go work init .
go work edit -replace=github.com/kerynex/kerynex-proto=../kerynex-proto
```

Run the following commands from this repository.

```sh
mkdir -p bin
go build -o bin/kerynex-cli .
./bin/kerynex-cli --help
go test ./...
```

The help page verifies that the executable starts. Signing in and exchanging messages require a reachable server and gateway.

Use `/thread 104` to open the discussion containing message 104. Type to reply to its root or use `/reply 102 text` to target a loaded message. Try `/reply 102 /file ./notes.txt` for an attachment. PgUp fetches older replies and `/back` returns to the conversation. Opening the conversation marks its current end as read. Browsing a thread leaves that position unchanged. Requires a thread-capable server.

## Privacy, reporting and account deletion

With a server supporting `SafetyService`, press **Ctrl+G** after signing in. Run these inside the privacy panel. Use `report MSG abuse` to report another sender, `support TEXT` for a private request or appeal, and `cases` to check the reply. A moderator can inspect reported content. Never include credentials.

Use `share MSG AGENT` for one message you wrote. Append `file` to authorize its attachment and thumbnail. Check the recipient before typing `SHARE`. Access lasts one hour. See `grants` and `revoke ID`. An external operator may retain copies. Existing signed links can remain valid. Use `delete-account` and confirm with the dedicated code to permanently remove the account and sign out every device. Once confirmed, the CLI exits and clears this account’s local cache for the current server. If another instance holds the cache lock, close it and retry `cache clear` with the specified account key. Deletion queues your messages and uploads for removal. Other devices, external copies and backups may retain data. [Private help and account deletion](https://kerynex.codectn.com/help) · [Default service privacy policy](https://kerynex.codectn.com/docs/service).

## Connect to a server

The default API address is `https://kerynex.codectn.com`. Run `./bin/kerynex-cli --login` to open the login screen. Sign in with your email and password. When email verification is enabled, you can also register, sign in or recover your password with an emailed code. Saved environments take precedence. To save a separate environment and select it for one session, run the following commands.

```sh
./bin/kerynex-cli env create local --server http://localhost:8080
./bin/kerynex-cli env list
./bin/kerynex-cli --env local --login
```

Create an environment only once. The `env use local` command persists the selection. Use `account list` to inspect registered accounts. Use HTTPS for remote servers.

Append these commands or flags to `bin/kerynex-cli`.

| Task | Command or flag |
| --- | --- |
| List accounts in a specific environment | `--env local account list` |
| Pick an account for this session | `--account <identity>` |
| Skip automatic sign-in | `--login` |

With an existing session, the CLI retries endpoint discovery if the service is unavailable at startup. When the service returns, it reconnects and syncs missed messages.

## Headless messaging

Use the active session or add `--account user_123` after a subcommand. Commands only read the saved access token. Sign in again in the terminal UI when it expires. Alternatively, inject both `KERYNEX_SERVER` and `KERYNEX_TOKEN` without account or config flags. Use HTTPS for remote servers and keep credentials off the command line.

```sh
bin/kerynex-cli message cursor
printf '%s' 'hello' | bin/kerynex-cli message send --conversation 42 --client-id 701
bin/kerynex-cli message get --conversation 42 --id 101
bin/kerynex-cli message history --conversation 42 --limit 20 --before 101
printf '%s' 'reply' | bin/kerynex-cli message send --conversation 42 --reply-to 101
bin/kerynex-cli message history --conversation 42 --thread 101 --after 0
bin/kerynex-cli message watch --conversation 42 --sn 120
```

Use `message source --conversation 42 --id 102` on a reply to fetch its direct parent. Read `thread_root_id` for the discussion and `reply_to.message_id` for the parent. A quoted preview conveys no access rights. An unavailable source fails with empty stdout.

In a user session, verify your message, recipient and file before granting one hour of access. Replace all sample IDs. Omit `--include-attachment` for plain messages. Revoke by the listed `grant_id`. Existing links and copies may remain usable.

```sh
bin/kerynex-cli message grant --conversation 42 --id 101 --agent 27 --confirm --include-attachment
bin/kerynex-cli message grants --conversation 42 --id 101
bin/kerynex-cli message revoke --conversation 42 --id 101 --grant 88
```

Replace the example IDs. Text input preserves newlines. Use `send --json` for a protobuf JSON `MessageBody`, including IDs of previously uploaded files. Choose a fresh `--client-id` per send and reuse it only for the same retry within the server deduplication window. Page backward with the minimum returned message ID as `--before`, or forward with the maximum as `--after`.

One-shot commands write JSON with decimal strings for 64-bit IDs. Errors exit nonzero with diagnostics on stderr. For a user session, start with the `sn` from `message cursor`. Watch polls every second with transient backoff. Add `--once` to drain pending pages and exit. Each JSONL record contains `sn` and optionally `message_envelope`. A cursor alone advances past filtered events. Save the last processed cursor per server, user and filter. Resume from that exclusive value. If it expires, capture a fresh cursor before rebuilding from history and reconcile by message ID and revision. Agents can use permitted message operations and receive live events through the [Go example](https://github.com/kerynex/kerynex-x/tree/main/examples/scoped-agent).

## Message tools and device sync

```sh
bin/kerynex-cli workspace find --chat 42 --view mentions --sender 7
bin/kerynex-cli workspace mark --chat 42 --id 101 --kind saved
bin/kerynex-cli workspace forward --chat 42 --to 88 --ids 101,102 --batch 8001 --merge
bin/kerynex-cli workspace state --chat 42
printf '%s' 'draft' | bin/kerynex-cli workspace state --chat 42 --anchor 101 --save --version 0
printf '%s' 'build,review' | bin/kerynex-cli workspace settings --keywords
bin/kerynex-cli workspace presence --user 7
```

Use `find --view` with saved, pin, later, mentions, inbox, threads, media, image, video, audio or file. Time bounds are Unix milliseconds, inclusive for `--from` and exclusive for `--until`. In one chat, pass a nonzero `next_before_id` to `--before`. Global text search scans up to 100 messages in each of 12 recent chats. Use `--remove` to clear a personal mark. The inbox skips muted chats. Use `message send --mention ID` to create a structured mention.

Forward up to 20 text or Markdown messages from one chat as plain text. Omit `--merge` to send them separately. Reserve 20 consecutive client IDs per batch and reuse the exact arguments on retries. Draft sync uses plain text. Read the current version before writing. Empty input clears the draft. Specify `--thread` for a topic. Presence sharing defaults to off. Use `workspace settings --share-presence` to share with mutual contacts or `--share-presence=false` to stop sharing.

Owners can use `workspace admin --group ID --user ID`. Owners and admins can rotate a 24-hour invite with `workspace invite --group ID`, or add `--remove` to revoke it. Keep links private and pass them to `workspace join` via stdin.

## Typing and receipts

With client and server v0.4.0 or later, the TUI shares typing only on edits. One tick means a private message reached a peer device. Two mean the peer confirmed the conversation position. Use `/readers 104` for group readers and `/readers 104 800` to continue after user ID 800.

Scripts never infer human typing or reading. Explicitly confirm exact private deliveries after saving them. Confirm a read position only on foreground entry. Use a dedicated login device for online hints and refresh receipt snapshots on reconnect.

```sh
kerynex-cli activity confirm --chat 8589934593 --ids 10
kerynex-cli activity confirm --chat 8589934593 --through 10
kerynex-cli activity receipts --chat 42 --ids 104 --readers 104
kerynex-cli activity settings --typing=false --read=false
kerynex-cli activity watch --chat 42 --device "$KERYNEX_DEVICE"
```

## Track agent tasks

Use the task and run from desktop. Resume after version 3 in this example. Save the last processed `version` with its task ID. Protect JSON output because it may contain draft text.

```sh
bin/kerynex-cli task get --id 42 --run 1
bin/kerynex-cli task watch --id 42 --run 1 --after 3
bin/kerynex-cli task result --id 42 --run 1
```

Cancel with `task cancel --id 42 --run 1 --version 3` using the version you reviewed. Conflicts print current state and exit nonzero. The CLI cannot approve actions.

## Email and attachments

When email delivery is enabled, select verification code login and enter the six digits sent to your inbox. Send images, audio and video with `/media <path>` or Markdown with `/md <text>`. The terminal shows a summary and download command for media. Use `/file` to preserve the filename. In a conversation, use `/file <local path>` to send a file of up to 100 MiB or `/download <file ID>` to save an attachment under a new name. The status bar shows the saved path. The server selects the upload transport.

If the connection drops or storage returns a rate limit or temporary gateway error, downloads restart from the beginning using the same link. The client retries up to three times during the first minute while the link has more than two seconds left. If it expires, run `/download FILE_ID` again. Retrying large files uses additional bandwidth.

Uploads back off on HTTP 429. With a create-only signature, the client can also retry a lost connection or HTTP 408, 502, 503 or 504 up to three times. All retries reuse the original link and start at byte zero. The client allows at most eight retries in total, within the first minute and with more than two seconds left on the signature. A storage conflict stops the upload without confirming or sending it.

## Signed-in devices

From the conversation list, press `p` for your profile, then `d` for signed-in devices. Select another device with `j` or `k`, press `x`, then `y` to remove it or `n` to cancel. Press `r` to refresh or `Esc` to go back.

## Local data

The default configuration is `~/.kerynex/config.yaml`. Use `--config` to select another file. Account data lives under `~/.kerynex/servers/<scope>/accounts/user_<id>/`, isolated by environment name, server address and user ID. Check the active environment and server address before troubleshooting. Keep the data directory private.

Signing out clears local session credentials. Cached messages, downloads and profile details can remain. To remove local data, close all CLI windows for this environment and server, then check the account keys with `kerynex-cli cache list`. Back up any downloads you want to keep.

- `kerynex-cli cache clear user_123` removes one local account. Replace the example with a listed key. Omit the key to clear the current account. No other account becomes active automatically.
- `kerynex-cli cache clear --all` removes all local accounts and logs for this environment and server. Use `kerynex-cli log clear` to remove only the logs.

Clearing local data leaves the server account, other devices, server messages and files saved elsewhere intact. To revoke a device, remove it from the signed-in devices list first.

To uninstall, sign out first. If needed, back up downloads and clear local data before removing the executable. Use `Get-Command kerynex-cli` in PowerShell or `command -v kerynex-cli` in a POSIX shell to locate the installed copy. Remove only the executable you installed. For a package manager installation, use the same package manager to uninstall.

## Repository guide

| Path | Purpose |
| --- | --- |
| [`cmd/`](cmd/) | Environment, account, cache and log commands |
| [`internal/ui/`](internal/ui/) | Terminal views and interactions |
| [`internal/config/`](internal/config/) | Environment and account configuration |
| [`internal/service/`](internal/service/) | Login, messaging and synchronization |

## Releases

Push a new stable `vMAJOR.MINOR.PATCH` tag to publish a [GitHub Release](https://github.com/kerynex/kerynex-cli/releases) after the [workflow](.github/workflows/verify.yml) passes. Archives cover macOS, Linux and Windows on x86_64 and ARM64. The website installers and `kerynex-cli update` use the same `cli.json` manifest.

Check the downloaded file against `SHA256SUMS` or verify its build provenance with the GitHub CLI.

```sh
gh attestation verify ./FILE --repo kerynex/kerynex-cli
```

## Community

Project policies and issue forms are in Simplified Chinese.

[Contributing](CONTRIBUTING.md) · [Code of conduct](CODE_OF_CONDUCT.md) · [Security reporting](SECURITY.md)

## License

The source code and documentation are licensed under the [Mozilla Public License 2.0](LICENSE) (MPL-2.0). Third-party components retain their own licenses.

The license grants no trademark rights to the Kerynex name or logo. Please identify the publisher of any derivative distribution and avoid implying official endorsement.

Run `python3 scripts/package.py dist` to build six platform and architecture archives in a new directory. Each archive includes its own `THIRD_PARTY_NOTICES.txt`. After installation, run `kerynex-cli licenses` offline to read the same notices. Plain `go build` development builds omit this list.

Release packaging uses pinned modules with `GOWORK=off`. The isolated [Windows resource generator](scripts/winres/) embeds the product name and version in both Windows executables. Each version component must fit in 16 bits. This metadata does not provide an Authenticode signature.

## Personal follow-ups

Run `workspace follow create --chat 42 --id 101 --due 2030-06-10T09:30:00+08:00` to schedule a reminder. Scripts should choose a distinct `--request UUID` per operation and reuse it with identical arguments on retries. Read `workspace follow list --view inbox` using the returned `next_before_id` as `--before` until no cursor remains. Edits require the source IDs and current `--version`. Reschedule with `--due none` to clear the time.

Inspect the grant before `workspace follow delegate --chat 42 --id 101 --version 3 --grant 9 --confirm`. After Android approval and task completion, inspect the content and version with `task get --id 9`. Only run `workspace publish --chat 42 --id 101 --version 4 --task 9 --task-version 6 --confirm` to reply as yourself to everyone in the conversation. Replace all sample IDs and versions.
