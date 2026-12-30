import React from "react";
import ReactDOM from "react-dom/client";
import App from "./App";
import { api } from "./api";
import { loadPlatform } from "./platform";
import "@fontsource-variable/overpass";
import "@fontsource-variable/overpass-mono";
import "./style.css";

// The system's words are known before the first screen shows.
loadPlatform(() => api.platform()).then(() => {
  ReactDOM.createRoot(document.getElementById("root") as HTMLElement).render(
    <React.StrictMode>
      <App />
    </React.StrictMode>,
  );
});
