# Terminal reference

The terminal tools are four programs:

| Program | Use |
| --- | --- |
| `share` | Everything you need: send, receive, pair, sync, and the terminal app |
| `shared` | MeDrop itself. `share daemon start` runs it for you |
| `share-lan` | Lists devices on the local network and Tailscale |
| `share-pair` | Exports a pairing card or reads one |

Install them with the [installer](DOWNLOADS.md#terminal-tools), or use the
archives on the [download page](DOWNLOADS.md#terminal-tools).

## Start MeDrop

```sh
share daemon start   # start MeDrop in the background
share daemon status  # is it running?
share stop           # stop it
```

By default, `share daemon start` listens only on the networks you approved
for receiving. To use one address, pass `--listen IP:PORT` with a private IP.
Add `--foreground` to keep it in the current terminal.

## Devices and files

```sh
share devices                     # list paired devices
share send laptop ./report.pdf    # send one or more files
share send laptop ./a.jpg ./b.jpg
share text laptop "on my way"     # send text (also: share url laptop https://...)
share inbox                       # list what arrived
share inbox read KEY              # print a text item
share inbox save KEY ./folder     # save a file to a folder
share revoke laptop               # forget a device
```

`KEY` is the transfer key that `share inbox` prints. A saved file is never
overwritten. It gets a new name.

## Who can reach this device

```sh
share visibility                  # who can send to me
share visibility mine             # everyone, mine or off
share internet off                # reach your devices on other networks, on or off
share clipboard on                # share the clipboard between your own devices
share clipboard get               # print the newest copy from your other devices
cat error.log | share clipboard put   # copy onto your other devices
share kind server                 # what this is: laptop, desktop, server, nas, pi, phone, tablet
```

## Devices without MeDrop

```sh
share phone open ./photo.jpg      # show a code any phone can scan
share phone open                  # only receive from that phone
share phone status
share phone close
share send localsend:Pixel ./photo.jpg   # to a device with the LocalSend app
```

A LocalSend name is whatever that device claims. That is why it needs the
`localsend:` in front, and why `share send Pixel` only ever reaches a device you
added.

## Pairing

Pair in the terminal app, `share tui`. Both screens show the same six-digit code.
Compare the codes before you choose to trust the device.

`share pair NAME HOST:PORT FINGERPRINT` pairs with a device by its address and
full fingerprint. Get the fingerprint from the other device through a channel
you trust, not from the network.

## Status and checks

```sh
share status      # overall state
share doctor      # check the setup and report problems
share version     # the version of this build
share config      # show settings
```

## Terminal app

```sh
share tui
```

Start with `share daemon start`. The terminal app has the same devices as the
other apps. Press S for settings and g for the code for a phone without
MeDrop. It also has these clipboard tools, which live only here:

- `share clip` offers, pulls and receives clipboard text.
- `share history` lists the clipboard history.

## Sync

Sync keeps a folder on this computer the same as a folder on a paired device.
Changes go one way. The other device has to allow it first.

On the other device, allow a folder:

```sh
share sync-grants add project laptop ./projects
```

Here, `project` is the name of the grant, `laptop` is the device that sends,
and `./projects` is the folder it writes into. Allow deletes only if you
want them to happen:

```sh
share sync-grants add --allow-delete project laptop ./projects
```

On the sending computer, check first and then run:

```sh
share sync --peer desk --grant project --dry-run ./source
share sync --peer desk --grant project ./source
```

`--dry-run` only shows what would change. Options:

- `--gitignore` skips files that `.gitignore` names.
- `--exclude PATTERN` skips matching paths. Repeat it for more.
- `--delete` removes files that were removed from the source. Also needs the
  grant to allow deletes.

The desktop app does the same job from **Settings > Sync folders**.

## Temporary browser link

```sh
share share ./photo.jpg
```

Creates a link for one file that opens in a browser. The default link works
only on this computer. For another device, add `--listen` with a private
address, `--cert` and `--key`. Only do that with a certificate the other
device already trusts.

## Build from source

You need Go 1.26 or newer for the terminal tools.

```sh
go build -o share ./cmd/share
go build -o shared ./cmd/shared
```

The desktop app needs Go 1.26, Node.js 24 and Wails. See
[apps/desktop/README.md](../apps/desktop/README.md).

## Files on disk

| Platform | State folder (settings, keys, queue) |
| --- | --- |
| macOS | `~/Library/Application Support/device-share` |
| Linux | `~/.config/device-share` |
| Windows | `%AppData%\device-share` |

Use `share --state PATH` to use another folder. Received files are saved
where you chose. They are not in the state folder.

Put `--json` before the command name (`share --json devices`) for output that scripts can read.
