# Remote sessions

The editor runs on the remote host; only the TUI and the SSH connection are local:

```sh
ezh ssh devbox /srv/project      # start the session there if needed
ezh ssh --session project devbox # reattach to an existing one
ezh ssh --no-start --session project devbox
```

`ezh` must be installed in `PATH` on the remote host. The path is remote: use an absolute path or a relative one (`.` is the remote login directory); paths with spaces work because arguments are quoted, but `~` is not expanded. The session is an ordinary detached server, so `Ctrl-q d` / `:detach` only closes SSH — agents, LSP servers and unsaved buffers keep working on the remote machine, and `ezh ssh` brings them back. Use `ezh start [path]` on a machine to create a headless session without attaching at all.

## Configuration

Ports and keys go in `~/.ezh/config/config.toml`:

```toml
[remote]
ssh = "ssh"
args = ["-p", "2222", "-i", "~/.ssh/work"]
ezh = "ezh"          # remote executable, or an absolute path
```

If non-interactive SSH does not see `ezh` in `PATH`, set `remote.ezh` to its absolute path on the remote host. `--ssh-arg` adds one more argument for a single invocation. `ezh bridge` is the remote-side relay used by `ezh ssh`; it is normally started by SSH, not by hand.

## Implementation notes

`internal/remote` builds the shell-quoted remote command for `ezh start` and `ezh bridge`; `ezh ssh` attaches the ordinary client to the ssh process's stdio. Never pass a remote path unquoted on the command line: ssh joins its command arguments with spaces.
