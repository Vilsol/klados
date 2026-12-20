# Steps of the shell walk-through, sourced by verify/shell-xvfb.sh (x,
# key, typ, click, shot are defined there). Coordinates are for a
# 1600x1000 screen at scale 1.
shot 01-home
click 600 200 # the first context's card
sleep 4
shot 02-cluster-overview
key ctrl+k
typ "dpl"
shot 03-palette-fuzzy
key Return
sleep 3
shot 04-list-deployments
x mousemove 700 228 click 1 click 1 # double click opens the detail page
sleep 2
click 470 147 # the plugin's tab
sleep 2
shot 05-plugin-tab
key ctrl+t
sleep 1
key ctrl+k
typ "pods"
key Return
sleep 4
shot 06-pods-in-second-tab
x mousemove 700 228 click 3
sleep 1
shot 07-row-context-menu
key Escape
x mousemove 700 256 click 1 click 1
sleep 2
click 366 147 # YAML
sleep 2
shot 08-detail-yaml-editor
click 1446 112 # Shell
sleep 4
typ "echo hello from klados exec; printf '\\033[32mgreen\\033[0m \\u4e2d\\u6587\\n'"
key Return
sleep 1
shot 09-panel-terminal
click 1380 112 # Logs
sleep 3
shot 10-panel-logs
key ctrl+Prior
sleep 1
shot 11-tab-switch-keeps-plugin-tab
key ctrl+Next
sleep 1
shot 12-tab-switch-keeps-yaml
x mousemove 244 400 mousedown 1 mousemove 300 400 mousemove 360 400 mouseup 1
sleep 0.5
x mousemove 920 673 mousedown 1 mousemove 920 600 mousemove 920 520 mouseup 1
sleep 1
shot 13-splitters-dragged
key ctrl+comma
sleep 2
shot 14-settings
key ctrl+j # hide the panel
click 719 224 # Theme: Light
sleep 1
shot 15-light-theme
key question
sleep 1
shot 16-help
key Escape
key ctrl+k
typ "typed conf"
key Return
sleep 1
typ "team-b"
shot 17-typed-confirm-disabled
key ctrl+a
typ "team-a"
sleep 0.5
shot 18-typed-confirm-enabled
key Escape
sleep 0.5
key ctrl+k
typ "modal form"
key Return
sleep 1
key Tab
key Tab
key Tab
key Tab
shot 19-modal-focus-trap
key Escape
sleep 0.5
click 527 25 # namespaces
sleep 1
shot 20-namespace-select
click 527 80
sleep 0.5
click 527 112
sleep 0.5
key Escape
key ctrl+k
typ "pods"
key Return
sleep 3
shot 21-pods-two-namespaces
x mousemove 1395 25
sleep 2
shot 22-tooltip
key ctrl+k
typ "error toast"
key Return
sleep 0.5
shot 23-toast
click 1000 600
key Tab
key Tab
key Tab
sleep 0.5
shot 24-focus-ring-tab
key ctrl+shift+t # dark again
key ctrl+shift+t # system
key ctrl+j
sleep 1
key ctrl+k
typ "pop out"
key Return
sleep 3
pop=$(x search --name "klados: " 2>/dev/null | head -1 || true)
[ -n "$pop" ] && x windowmove "$pop" 520 330
sleep 2
shot 25-popout-window
key ctrl+k
typ "bring back"
key Return
sleep 2
shot 26-popout-closed
x windowsize "$wid" 1200 800
sleep 2
shot 27-resized
key ctrl+b
sleep 1
shot 28-sidebar-collapsed
