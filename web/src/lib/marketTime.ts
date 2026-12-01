import { durationText } from "../components/StateSince";

// Times of a market session in the user's own (browser) time zone and clock style.

// localTime is the time of day of iso in the browser's time zone ("" when absent).
export function localTime(iso?: string): string {
  return iso ? new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "";
}

// closesIn says how long until iso from now ("" when absent or past): "2 h 10 min".
export function closesIn(iso: string | undefined, now: number): string {
  if (!iso) return "";
  const ms = new Date(iso).getTime() - now;
  return ms > 0 ? durationText(ms) : "";
}

// localZone names the browser's time zone for a tooltip, e.g. "Europe/London".
export function localZone(): string {
  try { return Intl.DateTimeFormat().resolvedOptions().timeZone ?? ""; } catch { return ""; }
}
