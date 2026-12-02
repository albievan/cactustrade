// R73: the summary e-mail interval, any number of minutes from 1 to 1440 (a day), with the
// usual choices offered as suggestions.
export const intervalChoices = [1, 5, 15, 20, 30, 60, 240, 1440];

export function intervalLabel(minutes: number): string {
  if (minutes >= 1440 && minutes % 1440 === 0) { const d = minutes / 1440; return `${d} day${d === 1 ? "" : "s"}`; }
  if (minutes >= 60 && minutes % 60 === 0) { const h = minutes / 60; return `${h} hour${h === 1 ? "" : "s"}`; }
  return `${minutes} minute${minutes === 1 ? "" : "s"}`;
}

export function IntervalInput({ id, value, onChange }: { id: string; value: number; onChange: (minutes: number) => void }) {
  return (
    <div className="input-group w-auto" style={{ maxWidth: "14rem" }}>
      <input id={id} type="number" min={1} max={1440} step={1} required className="form-control" list={id + "-choices"}
        value={Number.isFinite(value) && value > 0 ? value : ""} onChange={(e) => onChange(Math.round(Number(e.target.value)))} />
      <span className="input-group-text">minutes</span>
      <datalist id={id + "-choices"}>
        {intervalChoices.map((m) => <option key={m} value={m}>{intervalLabel(m)}</option>)}
      </datalist>
    </div>
  );
}
