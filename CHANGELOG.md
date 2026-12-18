# Changelog

## v0.1.2

- Start stopped registered jobs using their saved configuration without specifying a program.
- Include the release version in archive and checksum filenames.

## v0.1.1

- Prevent normally spawned console descendants from opening a terminal window.

## v0.1.0

- Manage detached Windows command-line jobs: start, list, inspect, follow logs,
  stop, restart, and delete.
- Start jobs from a YAML configuration file and reload validated changes on restart.
- Publish Windows AMD64 and ARM64 ZIP archives with checksums and license notices.
- Report build version, commit, and date with `runinbg version`.
