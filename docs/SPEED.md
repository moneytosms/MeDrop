# How fast MeDrop sends

Median seconds from starting a send until every file is saved, with every received file checked by SHA-256. Lower is better.

| Sending | MeDrop 1.5.0 | MeDrop 1.1.0 | croc 11.6.4 |
| --- | --- | --- | --- |
| One 4 KiB file | 0.032 | 0.027 | 0.12 |
| One 1 MiB file | 0.034 | 0.032 | 0.12 |
| One 100 MiB file | 0.11 | 0.39 | 0.17 |
| One 1 GiB file | 0.68 | 1.77 | 1.42 |
| 1000 files of 4 KiB | 0.23 | 4.16 | 0.53 |
| 500 files of 3 MiB | 1.96 | 4.95 | 3.53 |

## Read this first

- **Both ends ran on one computer.** This shows what the software costs, not how fast your network is. Over Wi-Fi the network is usually the limit, and large files will be much closer to each other.
- **The croc comparison is not like for like.** MeDrop was already open and paired, as it is in daily use. croc starts for each send and agrees a key from a code, which it is designed to do. Its time includes both.
- **One small file is a few milliseconds slower than in 1.1.0,** which now writes the file's name to disk before saying it arrived.
- Disks are uneven. The slowest of five runs was 4.9 s for the 500 files.
- Only croc is timed: the other apps in the [comparison](COMPARISON.md) have no way to script both ends the same way here, or were not tried.
- Many small files to or from a device still on 1.1.0 are as slow as before. Update both.

## Setup

Intel Core i7-13620H laptop, 16 GB, Linux 7.3, btrfs on an encrypted drive, no internet connection. Runs: 15 for the two smallest, 7 for 100 MiB, 5 for the rest. Files are random bytes, so nothing compresses.

## Run it yourself

```sh
go build -o shared ./cmd/shared
python3 benchmarks/send_speed.py --daemon ./shared --croc "$(command -v croc)"
```

Add `--baseline` with an older `shared` to compare two versions. It needs Python 3.11 or newer.
