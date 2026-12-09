import { useEffect, useRef, useState } from "react";
import { downloadTable, type TableFormat } from "../lib/api";
import { oneOf } from "../lib/prefs";

// SideFilter is the filter row the orders and the activity share (R113, R114): everything,
// long only, short only, or crypto only (a coin is always long: R96).
export type SideFilter = "" | "long" | "short" | "crypto";
export const isSideFilter = oneOf(["", "long", "short", "crypto"]);

export function SideFilterButtons({ value, onChange, counts, label }: {
  value: SideFilter; onChange: (v: SideFilter) => void; counts?: Record<SideFilter, number>; label: string;
}) {
  const pick = (v: SideFilter, text: string, icon: string) => (
    <button key={v} type="button" className={"btn " + (value === v ? "btn-secondary" : "btn-outline-secondary")} aria-pressed={value === v}
      onClick={() => onChange(v)}>
      {icon && <i className={"bi me-1 " + icon} aria-hidden="true" />}{text}
      {counts && <span className="badge text-bg-light ms-1">{counts[v]}</span>}
    </button>
  );
  return (
    <div className="btn-group btn-group-sm" role="group" aria-label={label}>
      {pick("", "All", "")}{pick("long", "Long", "bi-arrow-up-right")}{pick("short", "Short", "bi-arrow-down-right")}{pick("crypto", "Crypto", "bi-currency-bitcoin")}
    </div>
  );
}

export const FORMATS: { id: TableFormat; label: string }[] = [
  { id: "xlsx", label: "Excel (.xlsx)" },
  { id: "csv", label: "CSV" },
  { id: "json", label: "JSON" },
  { id: "xml", label: "XML" },
  { id: "html", label: "HTML" },
  { id: "sqlite", label: "SQLite database" },
];

// ExportMenu turns the rows a tile shows (as filtered) into a file. rows() is called on click,
// so the file holds what is on screen at that moment.
export function ExportMenu({ title, columns, rows, disabled }: {
  title: string; columns: string[]; rows: () => string[][]; disabled?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const box = useRef<HTMLDivElement>(null);
  // An open menu closes on a click outside it or on Escape.
  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => { if (box.current && !box.current.contains(e.target as Node)) setOpen(false); };
    const esc = (e: KeyboardEvent) => { if (e.key === "Escape") setOpen(false); };
    document.addEventListener("mousedown", away);
    document.addEventListener("keydown", esc);
    return () => { document.removeEventListener("mousedown", away); document.removeEventListener("keydown", esc); };
  }, [open]);
  const run = async (format: TableFormat) => {
    setOpen(false);
    setBusy(true);
    setError("");
    try {
      await downloadTable({ title, format, columns, rows: rows() });
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="dropdown position-relative" ref={box}>
      <button type="button" className="btn btn-sm btn-outline-secondary dropdown-toggle" aria-expanded={open} aria-haspopup="menu"
        disabled={disabled || busy} onClick={() => setOpen((o) => !o)} title={`Export ${title.toLowerCase()} as shown`}>
        <i className="bi bi-download me-1" aria-hidden="true" />{busy ? "Exporting…" : "Export"}
      </button>
      {open && (
        <ul className="dropdown-menu dropdown-menu-end show" role="menu" aria-label={`Export ${title}`} style={{ right: 0, left: "auto" }}>
          {FORMATS.map((f) => (
            <li key={f.id} role="none">
              <button type="button" role="menuitem" className="dropdown-item" onClick={() => void run(f.id)}>{f.label}</button>
            </li>
          ))}
        </ul>
      )}
      {error && <div className="text-danger small mt-1" role="alert">Export failed: {error}</div>}
    </div>
  );
}
