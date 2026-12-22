import {mount} from "svelte";
import "./gallery.css";
import Gallery from "./Gallery.svelte";

const params = new URLSearchParams(location.search);
document.documentElement.classList.add(params.get("theme") ?? "dark");
document.documentElement.dir = params.get("dir") ?? "ltr";
mount(Gallery, {target: document.getElementById("app") as HTMLElement, props: {only: params.get("case") ?? undefined}});
