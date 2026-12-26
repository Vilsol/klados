# Making a release

A release is a tag. `.github/workflows/release.yml` builds the packages of the desktop app for it and
publishes them on GitHub, with notes made from the merged pull requests.

1. `mise run gate` passes on `main`. So do the checks that need more than it has: `mise run docker:check`
   (Docker) and `mise run test:realapi` (Nix).
2. If something changed that packages are built from, build them without publishing: start the workflow
   "Release" by hand on `main` (Actions, Run workflow). A pull request that changes `build/`, a Taskfile,
   `mise.toml`, `go.mod` or the workflow does so by itself.
3. Tag and push: `git tag v1.2.3 && git push origin v1.2.3`. A version with a hyphen (`v1.3.0-rc.1`) becomes a
   pre-release.
4. Look at the release: it has the seven files below. Install the one of your system over the last release.

The workflow runs all of `ci.yml` on the commit of the tag, beside the builds. If a job fails, nothing is published.
Fix it on `main` and tag the next version, or delete the tag (`git push origin :v1.2.3`) as long as nothing was
published for it.

| File | |
|---|---|
| `klados.deb`, `klados.rpm`, `klados.pkg.tar.zst` | They need the glibc of the system that built them (`ubuntu-24.04`, `release.yml`) and WebKitGTK 4.1 |
| `klados-x86_64.AppImage` | |
| `klados-darwin-universal.zip` | `klados.app`, signed ad hoc: macOS asks before it opens it |
| `klados-windows-amd64-installer.exe`, `klados-windows-amd64.exe` | Not signed: SmartScreen warns |

## Known vulnerabilities

`mise run ci:vuln` looks for them in the Go modules and in the npm packages of the web app. It is a part of ci, so one
that became known since the last merge stops a release, and a weekly run of ci on `main` tells of it before (GitHub
ends such runs in a repository where nothing happens for 60 days). Update what has it. If there is no fix, or klados
cannot be hurt by it, give it a line in `build/vuln/allowed.txt`, with the reason and a day after which it stops
releases again.

## The version

Nobody writes it down. The files that packages take it from have 0.0.1, and the workflow puts that of the tag in
its place (`build/stamp-version.mjs`). Windows and macOS get the numbers alone, without `-rc.1`. The program has the
whole of it, and says it in the first line of its log. In another build that line has what Go knows of the commit.

## What the workflow does not make

- The Docker image. `docker build -t klados .` builds it, and `deploy/kubernetes/klados.yaml` runs it.
- The native client. `VERSION=1.2.3 mise run native:packages` makes its deb, rpm and AppImage in `bin/packages`.
- The Nix packages of `flake.nix`. After a change of `go.mod` or `pnpm-lock.yaml`, `nix build .#klados` says
  which hash is out of date.

## Packages on your machine

`mise exec -- task linux:create:deb linux:create:rpm` puts them into `bin/`, and `mise run packages:check`
looks into them and starts them. Those are for looking at: they have the glibc and the libraries of your system.
The AppImage needs a system with GTK and WebKitGTK below `/usr`, so NixOS cannot build it.
