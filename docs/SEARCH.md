# Searching a list

`/` or Ctrl+F puts the keyboard into the search field of a list. What you type is words with spaces between
them, and a row has to match every one:

    ns:shop l:app=web -canary

finds what is in the namespace `shop`, has the label `app=web`, and does not have `canary` in its name.

## Words

| Word | Short | Finds rows |
|---|---|---|
| `web` | | with `web` in their name, in capitals or not |
| `"web 1"` | | with these characters in their name, the space too |
| `name:web` | `n:web` | the same as `web` |
| `namespace:shop` | `ns:shop` | in this namespace, by its whole name |
| `label:app=web` | `l:app=web` | with this label and value |
| `label:app` | `l:app` | with this label, whatever its value |
| `annotation:owner=ann` | `ann:owner=ann` | with this annotation and value |
| `annotation:owner` | `ann:owner` | with this annotation, whatever its value |
| `column:status=Running` | `col:status=Running` | with this value in a column of the list, also in a hidden one |
| `column:node` | `col:node` | with any value in this column |

A `-` in front turns a word around. Only names are found by a part of them and in any case: namespaces, labels,
annotations and the values of columns have to be the same, letter for letter.

While you type, klados offers the labels, namespaces, columns and values that the list has, with their counts.

## Examples

On this list of pods:

| Name | Namespace | Labels | Annotations | Status | Node |
|---|---|---|---|---|---|
| web-1 | shop | `app=web` `env=prod` | `note=on call` | Running | node-a |
| web-2 | shop | `app=web` `env=dev` | | Pending | |
| web-canary | shop-test | `app=web` | `owner=ann` | Running | node-b |
| db-0 | shop | `app=db` `env=prod` | | CrashLoopBackOff | node-a |
| coredns-x7 | kube-system | `k8s-app=kube-dns` | | Running | node-b |

| Search | Finds |
|---|---|
| `web` | web-1, web-2, web-canary |
| `WEB -canary` | web-1, web-2 |
| `ns:shop` | web-1, web-2, db-0 |
| `ns:shop l:env=prod` | web-1, db-0 |
| `l:app -l:app=web` | db-0 |
| `-ns:kube-system -l:env` | web-canary |
| `-ns:shop,kube-system` | web-canary |
| `ann:"note=on call"` | web-1 |
| `ann:owner` | web-canary |
| `column:status=Running ns:shop` | web-1 |
| `column:status=Pending column:status=CrashLoopBackOff` | web-2, db-0 |
| `-column:status=Running` | web-2, db-0 |
| `-column:node` | web-2 |
| `column:node=node-a -web` | db-0 |

Several values of one column are alternatives. It is the only place where a row need not match every word.

## Columns

The name of a column is written in small letters, with a hyphen for a space: `column:internal-ip=10.0.0.5` in the
list of nodes. Columns with an age, the squares of containers, an owner or a usage bar cannot be searched, and
`Name` has its own word. A value that klados has not loaded yet
([Metadata first](CONFIG.md#lists-and-memory)) matches nothing until it is there; the list says so.

## Quotes

Quotes go around the whole value, after the colon: `ann:"note=on call"`, `column:"status=Not Ready"`. Without
them the word ends at the space, and with them behind the `=` it does, too. `"` and `'` are the same; a value with
the one goes into the other. A comma in a value needs quotes as well.

## What it cannot do

| Not possible | Do this |
|---|---|
| `web OR db` | two searches, or a label that both have |
| `(web db)` | leave the parentheses out |
| `ns:shop,shop-test` | choose several namespaces at the top of the window |

The native client refuses these and says why. The web app takes no notice of them, so the list shows more rows
than you may expect.

There is no CEL in the field, and no pattern such as `web-*`: the part `web-` is enough.

## Keeping a search

The bookmark beside the field saves it, for this cluster or for all. See
[saved-filters.md](saved-filters.md).
