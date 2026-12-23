# hello-plugin

One template: a tab on the page of a Deployment, with a live table of the Deployments
beside it. No program, nothing to build.

```sh
klados plugin check .              # everything klados would say of it
klados plugin test .               # its case in testdata/; --update writes what is expected
klados plugin preview . --serve    # look at it in the browser
klados plugin pack .               # an archive to install or push
```

`klados plugin init` writes a plugin like this one.
