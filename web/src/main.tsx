import { StrictMode } from "react";
import { IconContext } from "@phosphor-icons/react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import "./styles.css";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    {/* One size and weight for every icon; play, pause and set favourites are filled. */}
    <IconContext.Provider value={{ size: "1.15em", weight: "bold" }}>
      <App />
    </IconContext.Provider>
  </StrictMode>,
);
