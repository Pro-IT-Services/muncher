import { t } from "../i18n";
import { previewCSS, SUBTITLE_COLORS, SUBTITLE_FONTS, type SubtitleStyle } from "../subtitleStyle";

const PREVIEW_HEIGHT = 180;

/** Controls for the look of text subtitles, with a preview over a picture. */
export function SubtitleStyleEditor({ value, onChange }: { value: SubtitleStyle; onChange: (s: SubtitleStyle) => void }) {
  const set = (p: Partial<SubtitleStyle>) => onChange({ ...value, ...p });
  return (
    <div className="sub-style">
      <div className="sub-preview" style={{ height: PREVIEW_HEIGHT }} aria-hidden>
        {/* Twice the true scale, so the letters are big enough to judge. */}
        <span className="sub-preview-line" style={previewCSS(value, PREVIEW_HEIGHT * 2)}>
          {t("This is how subtitles look.")}
        </span>
      </div>
      <div className="grid2">
        <label className="field">
          <span className="field-label">
            {t("Size")} <span className="muted">{value.size} %</span>
          </span>
          <input type="range" min={50} max={200} step={10} value={value.size} onChange={(e) => set({ size: Number(e.target.value) })} />
        </label>
        <label className="field">
          <span className="field-label">
            {t("Height above the bottom")} <span className="muted">{value.position} %</span>
          </span>
          <input type="range" min={0} max={40} step={1} value={value.position} onChange={(e) => set({ position: Number(e.target.value) })} />
        </label>
        <label className="field">
          <span className="field-label">
            {t("Background box")} <span className="muted">{value.background === 0 ? t("none") : `${value.background} %`}</span>
          </span>
          <input type="range" min={0} max={100} step={10} value={value.background} onChange={(e) => set({ background: Number(e.target.value) })} />
        </label>
        <label className="field">
          <span className="field-label">{t("Colour")}</span>
          <select value={value.color} onChange={(e) => set({ color: e.target.value as SubtitleStyle["color"] })}>
            {SUBTITLE_COLORS.map(([c, , name]) => (
              <option key={c} value={c}>
                {t(name)}
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          <span className="field-label">{t("Font")}</span>
          <select value={value.font} onChange={(e) => set({ font: e.target.value as SubtitleStyle["font"] })}>
            {SUBTITLE_FONTS.map(([f, , name]) => (
              <option key={f} value={f}>
                {t(name)}
              </option>
            ))}
          </select>
        </label>
        <label className="check">
          <input type="checkbox" checked={value.outline} onChange={(e) => set({ outline: e.target.checked })} /> {t("Dark outline around the letters")}
        </label>
      </div>
      <span className="field-hint">{t("For plain subtitles (SRT, WebVTT). Styled anime subtitles (ASS) and picture subtitles keep their own look.")}</span>
    </div>
  );
}
