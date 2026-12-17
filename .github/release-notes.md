## Downloads

- **Windows app:** [brugo-gui-windows-amd64.exe](https://github.com/hanmuk-oh/brugo/releases/download/@TAG@/brugo-gui-windows-amd64.exe). One file, nothing to install. It is not code-signed, so SmartScreen asks once: **More info** → **Run anyway**.
- **Linux app:** [brugo-gui-linux-amd64](https://github.com/hanmuk-oh/brugo/releases/download/@TAG@/brugo-gui-linux-amd64). Ubuntu 22.04 / Debian 12 or newer, Wayland or X11. `chmod +x` it and run it, or in one go:

  ```sh
  curl -fLo brugo https://github.com/hanmuk-oh/brugo/releases/download/@TAG@/brugo-gui-linux-amd64 && chmod +x brugo && ./brugo
  ```

- **Terminal version:** `brugo-tui-<os>-<arch>` for Linux, Windows and macOS, in the files below. Or install it with Go 1.26 or later:

  ```sh
  go install github.com/hanmuk-oh/brugo/cmd/brugo-tui@@TAG@
  ```

  Or, on Linux (x86-64; use `arm64` for ARM):

  ```sh
  curl -fLo brugo-tui https://github.com/hanmuk-oh/brugo/releases/download/@TAG@/brugo-tui-linux-amd64 && chmod +x brugo-tui
  ```

The apps offer to update themselves; `brugo-tui update` does it from the shell. `SHA256SUMS` lists a checksum for every binary.
