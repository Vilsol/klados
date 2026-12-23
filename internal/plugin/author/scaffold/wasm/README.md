# __DISPLAY__

A klados plugin: a tab on the page of a pod, a column in the list of pods, and a
Wasm module in Go (`main.go`) with the function behind the tab's advice.

```sh
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o dist/plugin.wasm .
klados plugin check .              # everything klados would say of it
klados plugin test .               # its cases in testdata/; --update writes what is expected
go test ./...                      # the same and more, from Go
klados plugin preview . --serve    # look at it in the browser
klados plugin pack .               # an archive to install or push
```
