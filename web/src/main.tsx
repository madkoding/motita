import { render } from "preact";
import App from "./App";
import "./index.css";
import "./themes.css";
import { initTheme } from "./theme";
import { applyWallpaper, loadWallpaper } from "./uiPrefs";

initTheme();
applyWallpaper(loadWallpaper());

render(<App />, document.getElementById("root")!);
