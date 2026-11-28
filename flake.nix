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

                vendorHash = "sha256-OcLSyZjYs4krbmDcxNf4TINzsfFe5ceSvrn6W4XL1Aw=";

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
                  hash = "sha256-ejCn/q4LIODO3UYqrHAc2qSIlaEWVJ30s7qTuMvHuOo=";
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
                '';

                meta = {
                  description = "Kubernetes desktop client";
                  homepage = "https://github.com/Vilsol/klados";
                  license = lib.licenses.mit;
                  mainProgram = "klados";
                  platforms = lib.platforms.linux;
                };
              }))
            { pnpm = pinnedPnpm; };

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
          default = pkgs.mkShell {
            buildInputs = with pkgs; [
              pkg-config
              gtk4
              webkitgtk_4_1
              webkitgtk_6_0
            ];
          };
        });
    };
}
