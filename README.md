<p align="center">
  <img src="assets/app-icon.svg" width="96" alt="brugo logo" />
</p>

<h1 align="center">brugo</h1>

<h3 align="center">A small client for OpenCollection API collections, in the terminal and on Windows and Linux.</h3>

<p align="center">
  <a href="https://github.com/hanmuk-oh/brugo/releases/latest">Download</a> ·
  <a href="#install">Install</a> ·
  <a href="#features">Features</a> ·
  <a href="#performance">Performance</a>
</p>

A personal project. It opens `opencollection.yml` collections (the open format
[Bruno](https://www.usebruno.com/) uses) and older `.bru` ones, and is written in Go. Send, edit and
test requests in a window, or over SSH, in WSL and anywhere else without one. It is one binary and
needs neither Node nor `bru`.

![brugo-tui showing a request and its response, with the collection tree on the left](assets/screenshot.png)

![The desktop app (on Windows) after running the sample collection](assets/screenshot-gui.png)

![A finished load test: totals, response times and requests each second](assets/screenshot-load.png)

## Install

Download from the [latest release](https://github.com/hanmuk-oh/brugo/releases/latest):

| You want | File |
|---|---|
| The Windows app | `brugo-gui-windows-amd64.exe` |
| The Linux app | `brugo-gui-linux-amd64` |
| The terminal version | `brugo-tui-<os>-<arch>` for Linux, Windows or macOS |

### Windows app (desktop)

One file with nothing to install. It is not code-signed, so Windows SmartScreen asks once: choose
**More info**, then **Run anyway**.

### Linux app (desktop)

- **Needs:** Ubuntu 22.04 / Debian 12 or newer, on Wayland or X11.
- **Run:** make it executable (`chmod +x brugo-gui-linux-amd64`) and start it. Or, in one go,
  download the latest release and run it:

  ```sh
  curl -fLo brugo https://github.com/hanmuk-oh/brugo/releases/latest/download/brugo-gui-linux-amd64 \
    && chmod +x brugo && ./brugo
  ```

- **Libraries:** a desktop install already has them. On a minimal one, install
  `libwayland-client0 libxkbcommon0 libxkbcommon-x11-0 libegl1 libx11-6 libx11-xcb1 libxcursor1
  libxfixes3`.

### Terminal version

Download `brugo-tui-<os>-<arch>` (on Linux x86-64:
`curl -fLo brugo-tui https://github.com/hanmuk-oh/brugo/releases/latest/download/brugo-tui-linux-amd64 && chmod +x brugo-tui`),
or install it with Go 1.26 or later:

```sh
go install github.com/hanmuk-oh/brugo/cmd/brugo-tui@latest
```

That installs `brugo-tui` in `$(go env GOPATH)/bin`. The desktop apps can't be installed this way.

## Update

This is for the terminal version and the desktop apps.

When a newer release exists, brugo says so at start and offers **Update** or **Cancel**. Nothing
is replaced unless you choose Update; after Cancel it does not ask about that version again. To
check later, run **Check for Updates** from the command palette (it offers a skipped version too).
You can also update the terminal version from the shell:

```sh
brugo-tui update
brugo-tui --version
```

The download is checked against the release's `SHA256SUMS`. Set `BRUGO_NO_UPDATE_CHECK=1` to stop
brugo looking for releases, or turn off **Check for updates at start** in Preferences.

## Privacy

brugo collects and sends no usage data, crash reports or identifiers, and has no accounts. The
only traffic is what you ask for: your requests, sign-in and token calls to the servers you name,
and the `git` commands you run, which use your own git. brugo also looks for a new
release at start (a plain request to github.com that carries no version or collection data; see
**Update** to turn it off).

## Build

Needs Go 1.26 or later. A C compiler is needed only for the Linux app.

```sh
make tui          # the terminal version, ./brugo-tui
make tui-all      # terminal binaries for Linux, Windows and macOS in dist/
make gui-windows  # the Windows app, ./brugo.exe
make gui-linux    # the Linux app, dist/brugo-gui-linux-amd64
make release      # everything a release carries except the Linux app, in dist/
```

The Linux app also needs the X11, Wayland and EGL development packages
(`libwayland-dev libxkbcommon-dev libegl1-mesa-dev libx11-dev libxkbcommon-x11-dev libx11-xcb-dev
libxcursor-dev libxfixes-dev` on Debian and Ubuntu). Without `make`, the terminal version builds with
`CGO_ENABLED=0 go build -o brugo-tui ./cmd/brugo-tui`.

The terminal version is used on Linux and WSL; its macOS and native Windows builds compile but have
not been tried. The desktop apps are newer than the terminal version.

## Run

```sh
./brugo-tui path/to/collection    # or run it with no argument inside a collection
```

The desktop apps take the same argument. With none, and outside a collection, they reopen the last
collection you had open.

Everything can be clicked. In the tree and the response a plain letter is enough; `?` lists every
key. While brugo has the mouse, hold `Shift` to select text the terminal's way.

## Run without a screen (CI)

```sh
brugo-tui run ./collection --env ci --env-var token=$TOKEN \
  --reporter-junit results.xml --reporter-html report.html
```

It exits with 0 when everything passed, 1 when a request, test or assertion failed, and 2 when the
run could not be made. Paths may name folders (`-r` for their subfolders) or single requests;
`brugo-tui run --help` lists the rest: tags, bail, delay, iterations and TLS.

Secret values are not stored in a collection, so give them with `--env-var`. The console output and
both reports mask them, along with what else looks like a credential.

```yaml
# GitHub Actions
- uses: actions/setup-go@v7
  with:
    go-version: stable
- run: go install github.com/hanmuk-oh/brugo/cmd/brugo-tui@latest
- run: brugo-tui run ./api-tests --env ci --env-var token=${{ secrets.API_TOKEN }} --reporter-junit results.xml
```

## Performance

Compared with Bruno 4.4.0 on the same Windows PC (i7-11700, 48 GB) in December 2026, with a
generated collection of 2,400 requests, each with one assertion and one test script (4,800 checks),
sent to a server on the same machine.

| Command line | brugo | Bruno CLI | Bruno CLI, developer sandbox |
| --- | --- | --- | --- |
| Run 2,400 requests | 2.8 s | 193–197 s | 11.4 s |
| CPU time for that run | 3.8 s | about 178 s | 11.3 s |
| Peak memory for that run | 60 MB | 246 MB | 447 MB |
| Run one request, start to exit | 0.10 s | 1.46 s | not measured |
| Peak memory for one request | 24 MB | 195 MB | not measured |

| Desktop app, the collection open | brugo | Bruno |
| --- | --- | --- |
| Memory at rest | 40 MB | 450 MB |
| Until the window appears | 0.5 s | 2.2 s |
| From start until the collection is usable | 0.8 s | about 3 s to start, 3.3 s to open |
| Processes | 1 | 4 |

What these numbers do and don't say:

**Run time and CPU**

- Most of the gap in run time is Bruno's default sandbox running test scripts. With
  `--sandbox=developer` the gap is far smaller.
- A run keeps its connections open between requests, so the time of a request in a run doesn't
  include connecting again. A single send still connects afresh.
- A server on the same machine shows the largest difference. Against an API that takes a while to
  answer, both spend most of the run waiting.

**Memory**

- While it runs several requests, brugo collects garbage less often: less CPU for more memory.
  `GOGC=100 brugo-tui run` gives the smaller footprint back, for about a quarter more CPU.
- Desktop memory is the private working set, as Task Manager shows it, summed over the app's
  processes.
- The first start of a newly downloaded or updated `brugo.exe` on Windows shows more memory, about
  77 MB instead of 45 MB with a small collection: the whole program file is read into memory once,
  as happens to any new program on that PC. From the second start on it is gone.

**How it was measured**

- Both desktop apps started with a new, empty profile; the figures are medians of three starts.
- On the command line the 2,400 requests were run six times with brugo, twice with Bruno (once
  with the developer sandbox), and the single request, in a collection holding only that one, at
  least five times.
- Scrolling and search were not measured, and brugo does less than Bruno (see
  [Limitations](#limitations)).

## Features

### Requests

- **Protocols:** HTTP, GraphQL (schema loading, docs and completion) and WebSocket. Params, headers,
  body, auth, vars, scripts, assertions, tests, docs and settings are editable.
- **Auth:** basic, bearer, API key and OAuth 2.0 (client credentials, password, authorization code
  with PKCE).
- **Variables:** collection and global environments, `.env`, runtime variables that persist between
  sends, prompt variables (`{{?Your question}}`) and `{{` completion.

### Responses

- **Viewing:** search, copy, save to a file or as an example, history, and test results.
- **Server-sent events:** `text/event-stream` responses are listed one by one while they arrive;
  scripts and tests run on the whole response once it ends or you stop it.

### Running and testing

- **Runner:** run a folder or the whole collection, optionally with folders in parallel.
  A finished run can be saved as one HTML report, with secrets masked, to share or keep as
  evidence. It opens in your browser once saved (on Windows, saving asks with Explorer's own dialog).
- **Load test:** put a request or a folder under load with the auth, environment and variables it
  already has: up to 200 requests at once for up to 30 minutes. Each request is sent once first
  with its scripts (a login, say), then resent without them. brugo shows the addresses and asks
  before it starts, then requests a second, failures, median, 95% and 99% times and a graph over
  time, and saves them as one HTML page. HTTP and GraphQL only. For heavy load or scenarios, use a
  load testing tool.

### Collections

- **Organising:** several collections and workspaces, folder and collection settings, cookies and
  cloning from git.
- **Finding:** the funnel beside the filter box (in the terminal, `Filter` or `f`) narrows the
  tree by method and tag; `#tag` in the box or the search finds by tag too.
- **Import and export:** import Postman, Insomnia, OpenAPI, Swagger, WSDL and Bruno files; export
  to Bruno or Postman.
- **Git:** changes (compared field by field), history, branches, stashes, fetch, pull and push.

### Around them

- **Command palette:** `Ctrl+P` (in the terminal and the desktop apps) searches commands, including
  **Check for Updates**; take out the `>` to search requests.
- **Tools:** code generation (curl, fetch, Python, Go), console and network log, external editor.
- **Window (desktop apps):** the top bar is the title bar, with its own minimize, maximize and close
  buttons on Windows and Wayland, and on X11 for the main window. `BRUGO_NATIVE_FRAME=1` brings back
  the system's.

Files changed by an editor or by git show up within a few seconds. Unsaved edits are never replaced,
and saving over a changed file asks first.

## Keys

| Key | |
|---|---|
| `s` / `Enter` | send (`s` on a folder runs it; `Esc` cancels) |
| `n` / `N` | new request / folder |
| `r` / `d` / `m` | rename / delete / menu |
| `J` `K` `H` `L` | move the item down, up, out, into |
| `1`…`8` | tabs of the focused half: request, or response (`1`…`4`); `Alt+` also works while typing |
| `[` `]` `x` | previous, next open request, close it (`Alt+P` `Alt+N` `Alt+W`) |
| `e` / `E` | environment / global environment |
| `/` | search requests and commands; in the response, find |
| `u` / `b` | type in the URL / the request |
| `PgUp` `PgDn` `Home` `End` | a page up or down, first, last (in the tree) |
| `t` / `y` | response: next tab / copy |
| `c` / `i` / `g` | generate code / history / Git |
| `` ` `` / `F12` | console and network drawer |
| `^R` `^S` `^N` `^P` | send / save / new request / command palette, also while typing |
| `^Space` | complete: variables, script helpers, GraphQL fields and arguments |
| `^O` | external editor (chosen in Preferences) |
| `Alt+M` / `Alt+T` | method list / body or auth type list |
| `Alt+Y` | copy what the focused part shows |
| `Alt+←` `→` `↑` `↓` | move to the part on that side |
| `Alt+V` | side by side or stacked |
| `+` `-` / `<` `>` | resize the split / the tree (or drag the dividers) |
| `Alt+S` | GraphQL schema documentation |
| `^Q` / `q` | quit |

## Certificates under WSL

A server signed by a company's own authority fails under WSL with `x509: certificate signed by
unknown authority` when only Windows trusts that authority. brugo then asks Windows (the
Local Machine and Current User stores, read once with `powershell.exe`) and accepts the server if
a Windows root vouches for it. The store is read only after that exact failure: a wrong host name
or an expired certificate is still refused, and nothing is read when **Verify SSL certificates**
is off or when only your **CA certificate** file is trusted. Switch it off in the terminal
version's Preferences (**Windows certificates**, shown only under WSL).

## OAuth 2.0 sign-in

The sign-in page opens in your default browser (the Windows one under WSL). A callback on
`localhost` or `127.0.0.1` is received automatically. For any other callback URL, or if the browser
can't reach brugo, paste the address the browser ended at (**Paste Redirected URL** in the command
palette). The implicit grant is not supported.

## Limitations

- gRPC requests can't be sent.
- Digest, NTLM, AWS v4, WSSE, OAuth 1 and Akamai EdgeGrid auth are not supported.
- Scripts can't `require` arbitrary npm packages.
- The Runner has no iteration data files.
- Git features need `git` on `PATH`.

## Settings and data

brugo keeps its own settings, separate from the Bruno app's, in `~/.config/brugo` on Linux and
`%APPDATA%\brugo` on Windows.

- **Response history** is stored there, in files only you can read. It holds response headers,
  bodies (up to 1 MB each) and the URL sent, so it may contain tokens.
- **Cookies** are stored as plain text, readable only by you.
- **Secret variables** work as in Bruno: only their names are written to the environment file. A
  value typed in brugo lasts until brugo exits.

| Env var | Purpose |
|---|---|
| `BRUGO_CONFIG_DIR` | settings folder |
| `BRUGO_WORKSPACE` | Bruno workspace that provides the global environments |
| `BRUGO_BROWSER` | program that opens the OAuth 2.0 sign-in page |
| `BRUGO_NO_UPDATE_CHECK` | don't look for newer releases at start |
| `BRUGO_NATIVE_FRAME` | desktop apps: keep the system's window frame |
| `BRUGO_DEBUG` | log engine start and stop to stderr |

## Sample collection

`examples/sample-api` has one folder each for sign-in methods, OAuth 2.0, REST, GraphQL, SOAP,
server-sent events, WebSocket and Kafka over HTTP, with scripts, tests and assertions. It talks
to [`examples/sample-server`](examples/sample-server):

```sh
go run -C examples/sample-server . &    # http://127.0.0.1:8080
./brugo-tui examples/sample-api
```

For the OAuth 2.0 authorization code requests, sign in with `kevin` / `hunter2`.

Some requests fail on purpose or for now: `users/get-missing-user` shows a failed assertion, and
`auth/not-in-brugo` holds sign-in methods brugo can't send yet (Bruno can).

## Development

The desktop apps are in `gui/`, built with [Gio](https://gioui.org); the terminal version is in
`cmd/brugo-tui` and `internal/`, and both share the engine.

Import and export use [Bruno's converters](https://github.com/usebruno/bruno) (MIT), built into
brugo and run by its own JavaScript engine. `internal/convert/js/` holds the source of that bundle;
`make converters` rebuilds it (this needs Node).

GitHub Actions tests and builds every push, the Linux app on Ubuntu 22.04 so that it runs on older
systems. A tag such as `v1.0.0` also makes a release with the binaries.

## License

brugo is under the [MIT license](LICENSE). `make tui-all` writes the licences of the libraries in
the binaries to `dist/THIRD-PARTY-NOTICES.txt`; releases include it.
