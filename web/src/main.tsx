import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { browserTransport } from "./api/transport";
import { App } from "./App";
import "./styles.css";
import "./map.css";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App transport={browserTransport()} />
  </StrictMode>,
);
