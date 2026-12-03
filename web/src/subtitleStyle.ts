import type { CSSProperties } from "react";
import { N_ } from "./i18n";

/** How text subtitles look: the server's default or the viewer's own.
 *  Styled (ASS/SSA) and picture subtitles keep their own look. */
export type SubtitleStyle = {
  size: number; // percent of the normal size, 50–200
  position: number; // gap under the lowest line, percent of the picture height, 0–40
  color: "white" | "yellow" | "cyan" | "green";
  background: number; // opacity of a dark box behind the text, 0–100
  outline: boolean; // dark edge and shadow around the letters
  font: "sans" | "serif" | "mono";
};

export const DEFAULT_SUBTITLE_STYLE: SubtitleStyle = { size: 100, position: 8, color: "white", background: 0, outline: true, font: "sans" };

export const SUBTITLE_COLORS: [SubtitleStyle["color"], string, string][] = [
  ["white", "#ffffff", N_("White")],
  ["yellow", "#ffe14d", N_("Yellow")],
  ["cyan", "#5ee7ff", N_("Cyan")],
  ["green", "#7dff8a", N_("Green")],
];

export const SUBTITLE_FONTS: [SubtitleStyle["font"], string, string][] = [
  ["sans", "system-ui, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif", N_("Sans serif")],
  ["serif", "Georgia, 'Times New Roman', serif", N_("Serif")],
  ["mono", "ui-monospace, Consolas, 'DejaVu Sans Mono', monospace", N_("Monospace")],
];

const colorOf = (s: SubtitleStyle) => SUBTITLE_COLORS.find(([c]) => c === s.color)?.[1] ?? "#ffffff";
const fontOf = (s: SubtitleStyle) => SUBTITLE_FONTS.find(([f]) => f === s.font)?.[1] ?? SUBTITLE_FONTS[0][1];
const OUTLINE = "0 0 2px #000, 0 0 3px #000, 1px 1px 2px #000, -1px -1px 2px #000, 0 2px 6px rgb(0 0 0 / 0.6)";

/** The text of subtitles over a picture height px tall: 5 % of it at
 *  normal size, as players usually draw them. */
export function textCSS(s: SubtitleStyle, height: number): CSSProperties {
  return {
    color: colorOf(s),
    backgroundColor: `rgb(0 0 0 / ${s.background / 100})`,
    fontFamily: fontOf(s),
    fontSize: `${(height * 0.05 * s.size) / 100}px`,
    lineHeight: 1.25,
    textShadow: s.outline ? OUTLINE : "none",
  };
}

/** The settings preview: the text at its height above the bottom. */
export function previewCSS(s: SubtitleStyle, height: number): CSSProperties {
  return { ...textCSS(s, height), bottom: `${s.position}%` };
}
