import {mount} from "svelte";
import App from "./harness/App.svelte";
import "./app.css";

mount(App, {target: document.getElementById("app") as HTMLElement});
