//go:build !noopengl

package main

// gpuBuild says what the binary may use: Gio tries EGL/GLES first on
// Wayland and falls back to Vulkan; on X11 it uses EGL only.
const gpuBuild = "default (EGL, then Vulkan)"
