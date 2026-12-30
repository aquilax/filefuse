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
* `lftp`: one path per line from lftp's `find` command, or long-format entries
  from `find -l` (including size and modification time).
* `opendirindexer` (alias `oi`): one absolute URL per line. Each URL's hostname
  becomes a top-level directory, followed by its path.
* `ncdu`: an ncdu JSON export. The exported root directory and its descendants
  become the mounted tree; apparent file sizes and modification times are
  preserved when present.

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

Use ncdu's `-o` option to scan a directory and write its JSON export to a file.
The export is written to the current directory in this example:

```sh
ncdu -o directory-export.json /path/to/directory
filefuse --format ncdu directory-export.json /mnt/files
```

For an FTP server, save lftp's recursive path listing:

```sh
lftp -c 'open ftp://example.org; find /pub; bye' > lftp.txt
filefuse --format lftp lftp.txt /mnt/files
```

For file sizes and modification times, use lftp's long listing:

```sh
lftp -c 'open ftp://example.org; find -l /pub; bye' > lftp-long.txt
filefuse --format lftp lftp-long.txt /mnt/files
```

Install and run [opendirindexer](https://github.com/aquilax/opendirindexer):

```sh
go install github.com/aquilax/opendirindexer@latest
opendirindexer https://example.org/pub/ > urls.txt
filefuse --format oi urls.txt /mnt/files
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
