# Installing klados

Take the file for your system from the [releases](https://github.com/Vilsol/klados/releases).

| System | Install |
|---|---|
| Debian, Ubuntu | `sudo apt install ./klados.deb` |
| Fedora, openSUSE | `sudo dnf install ./klados.rpm`, `sudo zypper install ./klados.rpm` |
| Arch Linux | `sudo pacman -U klados.pkg.tar.zst` |
| Another Linux | `chmod +x klados-x86_64.AppImage`, then start it |
| NixOS, Nix | `nix profile install github:Vilsol/klados`, or try it with `nix run github:Vilsol/klados` |
| macOS 13.3 or newer | Unpack `klados-darwin-universal.zip` and move `klados.app` to Applications |
| Windows | Start `klados-windows-amd64-installer.exe`, or `klados-windows-amd64.exe`, which needs no installation |
| A browser, Docker, Kubernetes | [SERVE.md](SERVE.md) |

The files for Linux and Windows are for amd64, that for macOS is for Apple silicon and Intel. The flake also
builds for Linux on arm64.

**Linux.** klados shows its window with GTK 3 and WebKitGTK 4.1, which the deb, the rpm and the Arch package bring
along. They are built on Ubuntu 24.04. If your system has too old a glibc, or no WebKitGTK 4.1, your package
manager says so and installs nothing. The AppImage has GTK and WebKitGTK in it, and not glibc: on a system that is
too old it does not start.

**NixOS.** The files of the releases do not run there. In a configuration made with flakes:

```nix
inputs.klados.url = "github:Vilsol/klados";
# and in the configuration:
environment.systemPackages = [ inputs.klados.packages.${pkgs.stdenv.hostPlatform.system}.default ];
```

Do not let its input `nixpkgs-pnpm` follow yours, or it does not build.

**macOS.** The app is not signed by a developer that Apple knows, so macOS refuses to open it the first time. Then
open System Settings, Privacy & Security, and choose Open Anyway.

**Windows.** The files are not signed, so SmartScreen warns: More info, Run anyway. The window needs Microsoft Edge
WebView2, which Windows 11 has. The installer fetches it if it is missing; the other file does not.

## The first start

klados shows the clusters of your kubeconfigs. A click connects to one. Nothing is sent to a cluster before that,
and from the next start on klados connects to the last one by itself (Settings, General changes that).

It reads the files in `$KUBECONFIG`, or `~/.kube/config` if that is not set. Others are added with Import Kubeconfig
on the page of the clusters. klados follows what other programs change in these files and changes nothing in them
itself. The old login `auth-provider: oidc` keeps its new token there, as with kubectl.

If a cluster is missing or its login fails in the app, and kubectl works:

- An app that is started from a menu, the Dock or the Finder does not know what your shell sets. `KUBECONFIG` may
  be missing, and so may the folder of a program that the kubeconfig names for the login (`aws`,
  `gke-gcloud-auth-plugin`, `kubelogin`). Start `klados` in a terminal to see whether that is it; on macOS that is
  `/Applications/klados.app/Contents/MacOS/klados`. The full path of the program in the kubeconfig helps for good.
- What went wrong is in the log file, whose path and folder are in Settings, General. `KLADOS_LOG_LEVEL=debug klados` in
  a terminal says more ([all variables](COMMAND_LINE.md#environment-variables)).

To look around without a cluster: `klados --fake-cluster pods=1000,churn=10`. The clusters, their objects and the
settings are then made up, and gone when you quit.

If the window stays empty or klados ends at once on Linux: `KLADOS_WEBKIT_RENDERER=cpu klados`.

## Updating

Quit klados and install the newer file over it, as the first time; `nix profile upgrade klados` for Nix. klados does
not look for a newer version by itself.

Settings are kept. If their format changed, the old file stays beside the new one as `config.json.bak`. An older
klados reads the settings of a newer one as far as it understands them, and saves nothing.

## Removing

Pods of the volume browser end by themselves within an hour, if you set nothing else. To see whether there are any:

    kubectl get pods -A -l app.kubernetes.io/managed-by=klados

Then remove klados with `sudo apt remove klados`, `sudo dnf remove klados`, `sudo zypper remove klados`,
`sudo pacman -R klados` or `nix profile remove klados`, by deleting `klados.app` or the AppImage, or under Apps in the
settings of Windows. Your settings stay. They are in these folders:

### What klados writes

| | Linux | macOS | Windows |
|---|---|---|---|
| Settings, imported kubeconfigs | `~/.config/klados` | `~/Library/Application Support/klados` | `%LOCALAPPDATA%\klados` |
| State: clusters that were open, the window, and the log, `klados.log` | `~/.local/state/klados` | the same | the same |
| Plugins and what they store | `~/.local/share/klados` | the same | the same |
| Cache | `~/.cache/klados` | `~/Library/Caches/klados` | `%LOCALAPPDATA%\cache\klados` |

`XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_DATA_HOME` and `XDG_CACHE_HOME` move them, on every system. On Windows
the web view has a folder of its own, `%APPDATA%\klados.exe`. Imported kubeconfigs have your credentials in them:
delete the folder with the settings if somebody else gets the computer. Forgetting a cluster in its settings deletes
klados' copy of its kubeconfig; copies that earlier versions kept then are listed above the clusters, with a button that deletes them. klados keeps credentials out of the
log, where it knows them in what other programs and the clusters say. The names of your clusters, namespaces and objects
are in it: read it before you give it to somebody. Which file is what:
[Files that klados keeps](ARCHITECTURE.md#files-that-klados-keeps).

## Building it

With Nix, and nothing else:

    nix build github:Vilsol/klados
    ./result/bin/klados

With [mise](https://mise.jdx.dev), which fetches Go, Node and the other tools in the right versions:

    sudo apt install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev   # Ubuntu, Debian
    git clone https://github.com/Vilsol/klados
    cd klados
    mise install
    mise exec -- task build
    ./bin/klados

On macOS the first line is `xcode-select --install`, and Windows needs none. `mise exec -- task build:server` makes
`bin/klados-server`, which has `serve` and no window and needs no GTK. On NixOS build in `nix develop`: outside of it
the binary lacks what GTK needs for file dialogs.

Working on klados: [CLAUDE.md](../CLAUDE.md). Making the packages: [RELEASING.md](RELEASING.md).
