import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { api, type SystemStatus } from "./api";

// The trading mode of the account the user is working on comes from the server and is
// painted on <body data-mode=…> so every page shows demo (a blue header) or real money (a cactus-green
// header and frame, R89).
// failed says that the latest status read failed: the real-trading state is then unknown
// (the banner says so; it never reads a failure as "not armed").
interface ModeValue { status: SystemStatus | null; failed: boolean; refresh: () => Promise<void>; app: AppVersion | null }
const ModeContext = createContext<ModeValue>({ status: null, failed: false, refresh: async () => undefined, app: null });

// AppVersion is the version and build of the web app running in this page (R71), which is
// not always the server's: after an upgrade the server serves a newer build while an open
// page still runs the code it loaded. server is what the server runs now; outdated says the
// page is older than the server (reload to use the new version).
export interface AppVersion { version: string; build: string; outdated: boolean; server: { version: string; build: string } }

// loadedBundle is the main script this page loaded (e.g. main-Bkz9BxZQ.js; "" in tests).
export function loadedBundle(): string {
  const src = document.querySelector('script[type="module"][src*="/assets/main-"]')?.getAttribute("src") ?? "";
  return src.split("/").pop() ?? "";
}

// appVersion compares the page's own bundle with the one the server serves. The page's
// version is the server's as long as they match (kept from the last time they did).
export function appVersion(st: SystemStatus | null, own: string, kept: { version: string; build: string } | null): AppVersion | null {
  if (!st || !st.version) return null;
  const server = { version: st.version, build: st.build };
  const outdated = !!own && !!st.webBundle && st.webBundle !== own;
  const mine = outdated ? kept : server;
  return { version: mine?.version ?? "", build: mine?.build ?? "", outdated, server };
}

export function ModeProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<SystemStatus | null>(null);
  const [failed, setFailed] = useState(false);
  const own = useRef(loadedBundle());
  const kept = useRef<{ version: string; build: string } | null>(null);
  const refresh = useCallback(async () => {
    try {
      setStatus(await api.status());
      setFailed(false);
    } catch {
      setFailed(true); // keep the last known mode; the banner shows "state unknown"
    }
  }, []);
  useEffect(() => {
    void refresh();
    const t = window.setInterval(() => void refresh(), 30_000);
    return () => window.clearInterval(t);
  }, [refresh]);
  useEffect(() => {
    document.body.dataset.mode = status?.mode === "real" ? "real" : "demo";
    return () => { delete document.body.dataset.mode; };
  }, [status?.mode]);
  const app = appVersion(status, own.current, kept.current);
  useEffect(() => {
    if (app && !app.outdated) kept.current = { version: app.version, build: app.build };
  }, [app]);
  return <ModeContext.Provider value={{ status, failed, refresh, app }}>{children}</ModeContext.Provider>;
}

export function useMode(): SystemStatus | null {
  return useContext(ModeContext).status;
}

// useStatusFailed reports whether the latest status read failed.
export function useStatusFailed(): boolean {
  return useContext(ModeContext).failed;
}

// useAppVersion is the version and build of this page's web app (R71).
export function useAppVersion(): AppVersion | null {
  return useContext(ModeContext).app;
}

export function useRefreshMode(): () => Promise<void> {
  return useContext(ModeContext).refresh;
}
