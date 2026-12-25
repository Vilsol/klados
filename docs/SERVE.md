# klados serve

    klados serve

shows klados in a browser, at http://127.0.0.1:8080, for this computer only.

**klados has no login.** Whoever reaches it can do with your clusters what your kubeconfigs allow: read Secrets,
open shells, delete. They can also run programs on the computer that klados runs on, as its user, because a
kubeconfig that they import may name one. So the address is the lock: either only you reach it, or a proxy with
a login stands in front.

As long as klados listens on 127.0.0.1 it refuses requests for a host name that it does not know, so that no web
site that you visit can reach it through your browser. With any other `--addr` it answers to every name, and a web
site that has a name of its own point at your klados (DNS rebinding) can use it like you, unless `--allowed-host`
says which names are right:

    klados serve --addr 10.0.0.5:8080 --allowed-host klados.example.com

Then it answers to these, to `localhost`, to IP addresses and to the hosts of `--allowed-origin`, and to no other. Use it
with Docker and `kubectl port-forward`, as below: klados listens on every address there, and cannot see that only you
reach it. It is no login, and keeps out nobody but web sites.

## Never

- Publish it on the internet or in the network of an office without a login: no `--addr :8080` there, no
  `LoadBalancer`, no Ingress without one.
- `--allowed-origin "*"` outside of a test. Any web site that you visit can then use your clusters.
- Rely on read-only against people. It is there against mistakes, and whoever reaches klados can switch it off.
  What klados may do is up to the user of the kubeconfig, or the ServiceAccount.
- Run two of them on settings that they share over a network, such as one volume for two pods: only on one computer can
  klados be sure that a second one does not save.

## From another computer, without a proxy

    ssh -L 8080:127.0.0.1:8080 you@server

and http://127.0.0.1:8080 here is the klados there.

## With a proxy and a login

    klados serve --allowed-origin https://klados.example.com

| The proxy | Why |
|---|---|
| asks for the login on every path | The page, the API and the WebSockets are all of klados. `/healthz` alone says nothing |
| gives klados a host name of its own | It does not run below a path such as `/klados/` |
| has the address that browsers use in `--allowed-origin` | Without it klados on 127.0.0.1 refuses the name, and any klados refuses what comes from there if the proxy changes `Host`. It is the scheme and the name, with the port if that is not the usual one, and no `/` at the end |
| passes WebSockets on | Lists use `/websocket`, logs `/ws/logs/…`, shells `/ws/exec/…` |
| speaks HTTPS and HTTP/2 to the browser | Each tab keeps one request open for events. With HTTP/1.1 a browser has six connections to a host, so klados stands still from the sixth tab on. To klados HTTP/1.1 is enough; it also takes HTTP/2 without TLS |
| does not buffer answers | Events would come late or never |
| lets quiet connections be | Shells, logs and events send nothing while nothing happens. After the 60 seconds that proxies often have, a shell ends |
| lets large requests through | Plugins and manifests are often over 1 MB |

For nginx (1.25.1 or newer):

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ""      close;
}

server {
    listen 443 ssl;
    http2 on;
    server_name klados.example.com;
    ssl_certificate     /etc/nginx/klados.crt;
    ssl_certificate_key /etc/nginx/klados.key;

    # The login. auth_request does the same with a page of its own.
    auth_basic           "klados";
    auth_basic_user_file /etc/nginx/klados.htpasswd;

    client_max_body_size 0;

    location / {
        proxy_pass         http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header   Host $http_host;
        proxy_set_header   Upgrade $http_upgrade;
        proxy_set_header   Connection $connection_upgrade;
        proxy_buffering    off;
        proxy_read_timeout 1d;
        proxy_send_timeout 1d;
    }
}
```

The proxy and klados have to be on one computer, or in a network where nobody else reaches klados past the proxy.

`--tls-cert` and `--tls-key` give klados HTTPS and HTTP/2 without a proxy, and no login.

## What everybody shares

One klados is made for one person, or for people who may all do the same. Its browsers share

- the kubeconfigs, and which clusters are connected: who disconnects one does so for all. A link to a page
  of a cluster connects it, unless somebody disconnected it: then the page says so and has a button Connect,
- the settings, read-only too, the saved filters and the plugins, with what they were allowed.

The clusters see one user, whoever clicked, so their audit log does not say who it was. For several people run
one klados each, with its own settings folder and its own rights.

## What is different from the app

There are no port-forwards, which would listen on the server. Files are uploaded and downloaded by the browser.
A panel in a window of its own is a browser window. Kubeconfigs and settings are those of the user that klados
runs as, in the [same places](INSTALL.md#what-klados-writes).

## Docker

    docker build -t klados .
    docker run --rm -p 127.0.0.1:8080:8080 -v klados-data:/data klados --allowed-host localhost

then open http://127.0.0.1:8080 and import a kubeconfig. No image is published.

- In the image klados listens on every address, so `-p 127.0.0.1:…` is what keeps other computers out. `-p 8080:8080`
  opens it to your network.
- `--allowed-host localhost` is what keeps out the web sites that you visit, as said above. If you open klados under
  another name, give that one.
- All it keeps is in `/data`, imported kubeconfigs too. It runs as user 65532, and a file or folder that you mount
  has to be readable for that one.
- The image has klados and nothing else. A kubeconfig that needs a program for its login (`aws`,
  `gke-gcloud-auth-plugin`, `kubelogin`) does not work in it.
- 127.0.0.1 in a kubeconfig is the container, and not your computer.

## Kubernetes

    docker build -t registry.example.com/klados:1 .
    docker push registry.example.com/klados:1
    # write that name into deploy/kubernetes/klados.yaml, in place of registry.invalid/klados:1
    kubectl apply -f deploy/kubernetes/klados.yaml
    kubectl -n klados port-forward service/klados 8080:80

and http://127.0.0.1:8080 shows the cluster as the context `in-cluster`. The file has `--allowed-host localhost`, which
is right for this. If you expose the Service under a name, put that name there, too, or klados refuses it.

[klados.yaml](../deploy/kubernetes/klados.yaml) makes

- the namespace `klados`, a ServiceAccount, and one pod with a volume of 1 GiB for `/data`,
- a Service that only the cluster reaches. Every pod of the cluster does, if no NetworkPolicy says otherwise,
- the right to read: what the ClusterRole `view` has, and nodes, volumes, roles and the like. Not Secrets, so there
  are no Helm releases, and no changes. The comments in the file say what to bind for more. Whoever reaches the
  Service has it then, too.

Before you give it an Ingress, put a login into that, as above. Keep it at one replica: two would write the same
settings.
