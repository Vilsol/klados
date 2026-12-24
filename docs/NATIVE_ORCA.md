# Ten steps with Orca

What only somebody at the machine can tell: whether Orca says what the native client
gives it. The rest is tested without a screen reader (section 6.6 of
[NATIVE_PORT_PLAN.md](NATIVE_PORT_PLAN.md)). About ten minutes. The words may be in
another order, and Orca adds "list item", "button" and the like.

```bash
mise run native:run -- --fake-cluster pods=200,churn=5 --allow-writes
orca   # in another terminal, before or after; Insert+S has it be quiet
```

NixOS needs `services.gnome.at-spi2-core.enable = true`. If Orca is silent from the
start: `busctl --user status org.a11y.Bus`, and `mise run native:atspi`, which prints
what the client tells the same library on a virtual display, without a screen reader.

| | Do | Hear |
|---|---|---|
| 1 | Give the window the keyboard | The title of the window, then the cluster that the keyboard is on, with its state and server |
| 2 | Enter; when the pods are there, Down a few times | Each row: its name, "Namespace …, Ready 2/2, Status Running, …" |
| 3 | Ctrl+K, type `deploy`, Down, Escape | Each letter, then the match that Enter would take, and the next one |
| 4 | Enter on a pod, Ctrl+E for its YAML; Down, Ctrl+Right, Right | "YAML of Pod …", the number of lines and how to leave; then the line, the word, the character |
| 5 | Ctrl+Shift+[ on `metadata:`, then Down; Ctrl+Shift+] on it | "… lines folded"; Down goes to `spec:`, as on the screen |
| 6 | End, type `x`, Backspace; Shift+Home; Ctrl+Z | The `x`; the `x` that went; the text that is selected |
| 7 | Type `: :` behind a value and wait a second; Down, Up | "Error: …" with what is wrong with the line, again when you come back to it, and nothing of it elsewhere |
| 8 | Alt+Left, then Discard | The question about your changes, and its buttons |
| 9 | Enter on a pod, Alt+L for its log; wait; PageUp; Ctrl+Up | New lines, at most once a second ("12 new lines. …", or up to three of them); after PageUp nothing by itself, and the line that you walk to |
| 10 | Alt+T, Enter to open a shell, type `ls`, Enter; Ctrl+Shift+M, then Tab | What you type and what the program prints, once; the way out of the terminal |

To report: the step, what Orca said, and for silence whether the caret or the row moved
on the screen. `orca --debug-file=orca.log` has the events: `object:text-caret-moved`,
`object:text-changed`, `object:state-changed:focused`. The file has all that was on the
screen, values of Secrets that you revealed included.
