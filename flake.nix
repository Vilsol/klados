{
  description = "Klados — Kubernetes desktop client";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

    # Deliberately does NOT follow `nixpkgs`: pnpmDeps is a fixed-output
    # derivation whose hash depends on the exact pnpm version, so tracking a
    # consumer's nixpkgs breaks the build every time pnpm_10 is bumped there.
    # A dependency flake's non-followed inputs resolve from its own lock, so
    # this stays put until `nix flake update nixpkgs-pnpm` is run here.
    nixpkgs-pnpm.url = "github:NixOS/nixpkgs/61b7c44c4073f0b827768aff0049561b5110ea5a";
  };

  outputs = { self, nixpkgs, nixpkgs-pnpm }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forEachSystem = nixpkgs.lib.genAttrs systems;
      pkgsFor = system: nixpkgs.legacyPackages.${system};
    in
    {
      packages = forEachSystem (system:
        let
          pkgs = pkgsFor system;
          # pnpm 10.34.5, pinned via nixpkgs-pnpm above.
          pinnedPnpm = nixpkgs-pnpm.legacyPackages.${system}.pnpm_10;
          # The Go of mise.toml, not nixpkgs' newest.
          buildGoModule = pkgs.buildGo126Module;
          # nixpkgs ships the connect-go v1 generator; the code needs v2.
          # Keep the version in step with mise.toml and go.mod.
          protoc-gen-connect-go-v2 = pkgs.buildGoModule (finalAttrs: {
            pname = "protoc-gen-connect-go";
            version = "2.0.2";
            src = pkgs.fetchFromGitHub {
              owner = "connectrpc";
              repo = "connect-go";
              tag = "v${finalAttrs.version}";
              hash = "sha256-iZfWjbMOE2bWo6IbhwzfSYJCtm5yit/wMLKCY05gs4Q=";
            };
            vendorHash = "sha256-0XmH9V7Bbuzj//87Ev6KRy6ijsgh7K6JRhhM5WY7K38=";
            subPackages = [ "cmd/protoc-gen-connect-go" ];
            meta.mainProgram = "protoc-gen-connect-go";
          });
        in
        rec {
          klados = pkgs.callPackage
            ({ lib
             , buildGoModule
             , fetchPnpmDeps
             , pnpm
             , nodejs
             , pkg-config
             , gtk3
             , webkitgtk_4_1
             , wrapGAppsHook3
             , copyDesktopItems
             , makeDesktopItem
             , buf
             , protoc-gen-go
             , protoc-gen-connect-go
             , protoc-gen-es
             }:

              buildGoModule (finalAttrs: {
                pname = "klados";
                version = "0.0.1";

                src = lib.cleanSource ./.;

                vendorHash = "sha256-X8Ab34Emp3d32WrUVlqVULY99TkSFr35gwhK+zA0spA=";

                # Wails' webview2 package has Windows-only `//go:embed`
                # directives that trip `go mod download`'s embed resolver on
                # Linux. proxyVendor caches modules as zips so embeds are
                # never resolved during vendoring.
                proxyVendor = true;

                # The `goModules` sub-derivation only needs Go — strip
                # pnpm/node/desktop hooks (they require `pnpmDeps`, which
                # isn't relevant when just fetching Go dependencies).
                overrideModAttrs = old: {
                  nativeBuildInputs = builtins.filter
                    (x: !(builtins.elem x [
                      pnpm
                      pnpm.configHook
                      nodejs
                      wrapGAppsHook3
                      copyDesktopItems
                      buf
                      protoc-gen-go
                      protoc-gen-connect-go
                      protoc-gen-es
                    ]))
                    old.nativeBuildInputs;
                  preBuild = "";
                };

                # `pnpm` here is pinned by the nixpkgs-pnpm input, not taken
                # from the consumer's nixpkgs -- see the input's comment. The
                # fetch and the install hook must be the same pnpm, or the
                # store layout pnpmDeps produced will not match what the hook
                # expects.
                pnpmDeps = fetchPnpmDeps {
                  inherit (finalAttrs) pname version src;
                  inherit pnpm;
                  hash = "sha256-1MPBDpS48czajqrI84X53klDja3wdAxX+OEwvhylDSE=";
                  fetcherVersion = 3;
                };

                nativeBuildInputs = [
                  pkg-config
                  nodejs
                  pnpm
                  pnpm.configHook
                  wrapGAppsHook3
                  copyDesktopItems
                  buf
                  protoc-gen-go
                  protoc-gen-connect-go
                  protoc-gen-es
                ];

                buildInputs = [
                  gtk3
                  webkitgtk_4_1
                ];

                subPackages = [ "." ];
                tags = [ "production" ];
                ldflags = [ "-s" "-w" ];

                # `gen/` and `frontend/src/gen/` are gitignored, so ConnectRPC
                # code must be generated here before anything consumes it. Go's
                # `//go:embed all:frontend/dist` then requires the frontend to
                # be built before `go build` runs.
                preBuild = ''
                  buf generate
                  (cd frontend && pnpm run build)
                  go run ./build/notices klados
                '';

                desktopItems = [
                  (makeDesktopItem {
                    name = "klados";
                    desktopName = "Klados";
                    exec = "klados";
                    icon = "klados";
                    categories = [ "Development" ];
                    keywords = [ "kubernetes" "k8s" "wails" ];
                    terminal = false;
                  })
                ];

                postInstall = ''
                  install -Dm644 build/appicon.png \
                    $out/share/icons/hicolor/512x512/apps/klados.png
                  install -Dm644 LICENSE frontend/dist/third-party-notices.txt -t $out/share/doc/klados
                '';

                meta = {
                  description = "Kubernetes desktop client";
                  homepage = "https://github.com/Vilsol/klados";
                  license = lib.licenses.asl20;
                  mainProgram = "klados";
                  platforms = lib.platforms.linux;
                };
              }))
            { inherit buildGoModule; pnpm = pinnedPnpm; protoc-gen-connect-go = protoc-gen-connect-go-v2; };

          # The native client (CLAUDE.md, "Native client"), a Go module of its
          # own. After a change of its go.mod: vendorHash = lib.fakeHash, build,
          # and take the hash that Nix prints.
          native = pkgs.callPackage
            ({ lib
             , buildGoModule
             , makeBinaryWrapper
             , copyDesktopItems
             , makeDesktopItem
             , buf
             , protoc-gen-go
             , protoc-gen-connect-go
             , protoc-gen-es
             , util-linux
             , wayland
             , libxkbcommon
             , libglvnd
             , libdecor
             , glib
             , dconf
             , gsettings-desktop-schemas
             }:
              let
                # go-gui links nothing and opens these by soname. The GL driver
                # is the system's, which glvnd finds by itself.
                runtimeLibs = [
                  wayland
                  libxkbcommon
                  libglvnd
                  # Window frames on GNOME. Its GTK plugin would bring in GTK;
                  # the cairo one draws them too.
                  ((libdecor.override { gtk3 = null; }).overrideAttrs (old: {
                    mesonFlags = old.mesonFlags ++ [ "-Dgtk=disabled" ];
                  }))
                ];
              in
              buildGoModule {
                pname = "klados-native";
                version = "0.0.1";

                # What it is made of, so that nothing else builds it again.
                src = lib.fileset.toSource {
                  root = ./.;
                  fileset = lib.fileset.unions [
                    ./go.mod
                    ./go.sum
                    ./buf.yaml
                    ./buf.gen.yaml
                    ./proto
                    ./internal
                    ./spikes/nativeui/gogui/patches
                    ./spikes/nativeui/shell/patches
                    ./build/appicon.png
                    ./build/notices
                    ./LICENSE
                  ];
                };
                modRoot = "internal/native";

                vendorHash = "sha256-j8KBIUtZBok3N8kCdzWC2gP9kMA6OhvkneL+baStzS8=";
                # gogui.sh takes go-gui and go-glyph from the module cache to patch them.
                proxyVendor = true;
                overrideModAttrs = _: { preBuild = ""; };

                nativeBuildInputs = [
                  makeBinaryWrapper
                  copyDesktopItems
                  buf
                  protoc-gen-go
                  protoc-gen-connect-go
                  protoc-gen-es
                  util-linux
                ];

                env.CGO_ENABLED = 0;
                subPackages = [ "." ];
                # A run path and not LD_LIBRARY_PATH, which credential plugins
                # and the browser would inherit.
                ldflags = [ "-s" "-w" "-r" (lib.makeLibraryPath runtimeLibs) ];
                # Shrinking would drop the run path: nothing is linked.
                dontPatchELF = true;

                preBuild = ''
                  (cd ../.. && HOME=$TMPDIR buf generate)
                  modfile=$(bash ./gogui.sh)
                  (cd ../.. && go run ./build/notices -modfile "$modfile" klados-native)
                  export GOFLAGS="$GOFLAGS -modfile=$modfile"
                '';

                desktopItems = [
                  (makeDesktopItem {
                    # The window's app id (app.ID).
                    name = "klados-native";
                    desktopName = "Klados (native preview)";
                    comment = "Kubernetes desktop client, read-only preview";
                    exec = "klados-native";
                    icon = "klados-native";
                    startupWMClass = "klados-native";
                    categories = [ "Development" ];
                    keywords = [ "kubernetes" "k8s" ];
                    terminal = false;
                  })
                ];

                # go-gui asks gsettings for the system's theme.
                postInstall = ''
                  mv $out/bin/native $out/bin/klados-native
                  makeWrapper ${lib.getBin glib}/bin/gsettings $out/libexec/klados-native/gsettings \
                    --set GSETTINGS_SCHEMA_DIR ${glib.getSchemaPath gsettings-desktop-schemas} \
                    --set GIO_EXTRA_MODULES ${lib.getLib dconf}/lib/gio/modules
                  wrapProgram $out/bin/klados-native \
                    --prefix PATH : $out/libexec/klados-native
                  install -Dm644 ../../build/appicon.png \
                    $out/share/icons/hicolor/512x512/apps/klados-native.png
                  install -Dm644 ../../LICENSE notices/text/third-party-notices.txt -t $out/share/doc/klados-native
                '';

                meta = {
                  description = "Kubernetes desktop client, native preview (read-only)";
                  homepage = "https://github.com/Vilsol/klados";
                  license = lib.licenses.asl20;
                  mainProgram = "klados-native";
                  platforms = lib.platforms.linux;
                };
              })
            { inherit buildGoModule; protoc-gen-connect-go = protoc-gen-connect-go-v2; };

          default = klados;
        });

      apps = forEachSystem (system: {
        default = {
          type = "app";
          program = "${self.packages.${system}.default}/bin/klados";
        };
      });

      devShells = forEachSystem (system:
        let pkgs = pkgsFor system; in
        {
          # The same GTK 3 / WebKitGTK 4.1 the default build tag links (the
          # package above). A plain `go build` binary is not wrapped by
          # wrapGAppsHook3, so the shell provides the GSettings schemas GTK's
          # file chooser aborts without.
          default = pkgs.mkShell {
            buildInputs = with pkgs; [
              pkg-config
              gtk3
              webkitgtk_4_1
            ];
            shellHook = ''
              export XDG_DATA_DIRS="${pkgs.glib.getSchemaDataDirPath pkgs.gtk3}:${pkgs.glib.getSchemaDataDirPath pkgs.gsettings-desktop-schemas}''${XDG_DATA_DIRS:+:$XDG_DATA_DIRS}"
            '';
          };
        });
    };
}
