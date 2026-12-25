{
  # Shells for the native UI spikes only; the app's own flake is untouched.
  # nixpkgs is pinned to the revision the root flake.lock uses.
  description = "klados native UI spikes";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/6201e203d09599479a3b3450ed24fa81537ebc4e";

  outputs = { nixpkgs, ... }:
    let
      system = "x86_64-linux";
      pkgs = nixpkgs.legacyPackages.${system};
      # Gio links these with cgo (pkg-config) and dlopens libGLESv2 and
      # libvulkan, which the binary's RUNPATH (libglvnd) and
      # LD_LIBRARY_PATH (vulkan-loader) provide.
      gioBuild = with pkgs; [
        pkg-config
        wayland
        libxkbcommon
        libGL
        vulkan-headers
        libx11
        libxcursor
        libxfixes
        libxcb
      ];
      # go-gui is purego: nothing at build time, and at run time it dlopens
      # these by soname, which a plain binary on NixOS does not find.
      goguiRuntime = with pkgs; [
        wayland
        libxkbcommon
        libglvnd
        libdecor
        libgbm
      ];
      # FluidUI (Wails v3.2.0) without cgo: GTK 4 and what it stands on, by soname.
      # Not WebKitGTK, which only a webview asks for.
      wailsgpuRuntime = with pkgs; [
        gtk4
        glib
        pango
        cairo
        gdk-pixbuf
        graphene
        harfbuzz
        libglvnd
      ];
      # Qt 6 through miqt: cgo (C++) against Qt6Widgets. At run
      # time Qt needs its platform plugins (xcb in qtbase, wayland in
      # qtwayland), which a binary not wrapped by wrapQtAppsHook finds
      # only through QT_PLUGIN_PATH.
      qt = pkgs.qt6;
      qtBuild = [ pkgs.pkg-config qt.qtbase ];
      qtPlugins = "${qt.qtbase}/${qt.qtbase.qtPluginPrefix}:${qt.qtwayland}/${qt.qtbase.qtPluginPrefix}";
      # Driver libraries (libEGL_nvidia, Mesa) come from the system:
      # /run/opengl-driver/lib, which glvnd's dispatchers load.
      driverPath = "/run/opengl-driver/lib";
    in
    {
      # The same in one folder, for the run path of bin/klados-native (mise run
      # native:build).
      packages.${system}.gogui-libs = pkgs.buildEnv {
        name = "klados-native-libs";
        paths = map pkgs.lib.getLib goguiRuntime;
        pathsToLink = [ "/lib" ];
      };

      devShells.${system} = {
        gio = pkgs.mkShell {
          buildInputs = gioBuild;
          shellHook = ''
            export LD_LIBRARY_PATH="${pkgs.lib.makeLibraryPath [ pkgs.vulkan-loader pkgs.libGL ]}:${driverPath}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
          '';
        };
        # go-gui finds fonts by scanning XDG_DATA_DIRS/fonts (no
        # fontconfig); DejaVu makes the result the same on every machine.
        gogui = pkgs.mkShell {
          shellHook = ''
            export CGO_ENABLED=0
            export XDG_DATA_DIRS="${pkgs.dejavu_fonts}/share''${XDG_DATA_DIRS:+:$XDG_DATA_DIRS}"
            export LD_LIBRARY_PATH="${pkgs.lib.makeLibraryPath goguiRuntime}:${driverPath}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
          '';
        };
        wailsgpu = pkgs.mkShell {
          shellHook = ''
            export CGO_ENABLED=0
            export LD_LIBRARY_PATH="${pkgs.lib.makeLibraryPath wailsgpuRuntime}:${driverPath}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
          '';
        };
        qt = pkgs.mkShell {
          buildInputs = qtBuild;
          shellHook = ''
            export QT_PLUGIN_PATH="${qtPlugins}"
          '';
        };
        # Verification under a virtual display: Xvfb, xdotool, ImageMagick and
        # Mesa's software rasterizers (llvmpipe, lavapipe).
        verify = pkgs.mkShell {
          buildInputs = gioBuild ++ (with pkgs; [ xorg-server xdotool imagemagick mesa weston ]);
          shellHook = ''
            export MESA_LIB="${pkgs.mesa}/lib"
            export MESA_EGL_VENDOR="${pkgs.mesa}/share/glvnd/egl_vendor.d/50_mesa.json"
            export MESA_VK_ICD="${pkgs.mesa}/share/vulkan/icd.d/lvp_icd.x86_64.json"
            export SPIKE_GIO_LIBS="${pkgs.lib.makeLibraryPath [ pkgs.vulkan-loader pkgs.libGL ]}"
            export SPIKE_GOGUI_LIBS="${pkgs.lib.makeLibraryPath goguiRuntime}"
            export SPIKE_FONTS_SHARE="${pkgs.dejavu_fonts}/share"
            export SPIKE_QT_PLUGINS="${qtPlugins}"
            export SPIKE_FONTCONFIG="${pkgs.makeFontsConf { fontDirectories = [ pkgs.dejavu_fonts ]; }}"
          '';
        };
      };
    };
}
