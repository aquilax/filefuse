# filefuse

filefuse mounts filesystem text dumps as a read-only virtual filesystem. Files
in a dump appear as empty files; paths and directory structure are available to
filesystem tools. File size and modification time are preserved when the input
format provides them.

## Usage

```sh
filefuse --format FORMAT <dump-or-archive> <mountpoint>
```

`--format` is required. Supported values:

* `paths`: one relative path per line; a trailing `/` marks a directory.
* `find`: tab-separated path, size, modification time (Unix seconds), and type
  (`d` or `f`).
* `ls`: recursive long listing produced by GNU `ls -lR --time-style=+%s`.
* `lftp`: one path per line, such as the output of lftp's `find` command.
* `opendirindexer`: one URL per line. Set `--base-url` to the URL passed to
  opendirindexer so file paths are relative to that directory.

## Generate dumps

Plain paths:

```sh
find . -mindepth 1 \( -type d -printf '%P/\n' -o -type f -printf '%P\n' \) > paths.txt
filefuse --format paths paths.txt /mnt/files
```

GNU find output includes size, type, and modification time:

```sh
find . \( -type f -o -type d \) -printf '%P\t%s\t%T@\t%y\n' > find.txt
filefuse --format find find.txt /mnt/files
```

GNU ls output includes size and modification time:

```sh
ls -lR --time-style=+%s . > ls.txt
filefuse --format ls ls.txt /mnt/files
```

For an FTP server, save lftp's recursive path listing:

```sh
lftp -c 'open ftp://example.org; find /pub; bye' > lftp.txt
filefuse --format lftp lftp.txt /mnt/files
```

Install and run [opendirindexer](https://github.com/aquilax/opendirindexer):

```sh
go install github.com/aquilax/opendirindexer@latest
opendirindexer https://example.org/pub/ > urls.txt
filefuse --format opendirindexer --base-url https://example.org/pub/ urls.txt /mnt/files
```

## Archives

ZIP, TAR, and TAR.GZ archives can contain one or more text dumps. Each regular
archive member is parsed using the selected `--format`, and the member path
becomes a directory prefix in the mount. For example, `dumps.zip` containing
`potato.txt` with `tomato.txt` in its listing exposes
`/mnt/files/potato.txt/tomato.txt`.

Standalone GZ files are decompressed and parsed as one dump.

```sh
zip dumps.zip first.find second.find
tar -cf dumps.tar first.find second.find
tar -czf dumps.tar.gz first.find second.find
gzip -k first.find

filefuse --format find dumps.zip /mnt/files
filefuse --format find dumps.tar.gz /mnt/files
filefuse --format find first.find.gz /mnt/files
```
