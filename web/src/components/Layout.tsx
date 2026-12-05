import { useCallback, useEffect, useRef, useState } from "react";
import { NavLink, Outlet, useLocation } from "react-router-dom";
import { useSession } from "../lib/session";
import { useAppVersion, useMode } from "../lib/mode";
import { EventsBell } from "./EventsBell";
import { AccountSwitcher } from "./AccountSwitcher";
import { RealBanner } from "./RealBanner";
import { TradingLight } from "./TradingLight";
import { ExchangeLights } from "./ExchangeLights";
import { usePref, usePrefsSaveFailed, usePrefsSignOut } from "../lib/prefs";
import { applyTiles, isKeyList, toggled } from "../lib/tiles";

interface Item { to: string; icon: string; label: string; perm?: string; end?: boolean }

const sections: { title: string; items: Item[] }[] = [
  { title: "Trading", items: [
    { to: "/overview", icon: "bi-grid-1x2", label: "Overview" },
    { to: "/", icon: "bi-speedometer2", label: "Dashboard", end: true },
    { to: "/watchlist", icon: "bi-binoculars", label: "Watchlist" },
    // R96 (D91): the coins the crypto agent may trade, next to the share watchlist.
    { to: "/crypto-watchlist", icon: "bi-currency-bitcoin", label: "Crypto watchlist" },
    { to: "/orders", icon: "bi-receipt", label: "Orders" },
    { to: "/decisions", icon: "bi-journal-check", label: "Decision log" },
    { to: "/history", icon: "bi-clock-history", label: "History" },
    { to: "/analysis", icon: "bi-graph-up-arrow", label: "Analysis" },
    // R85: what each account learnt after the close (its track records), per account.
    { to: "/knowledge", icon: "bi-mortarboard", label: "Knowledge" },
    { to: "/risk", icon: "bi-shield-check", label: "Risk limits" },
    { to: "/exchanges", icon: "bi-bank", label: "Exchanges" },
  ] },
  { title: "Research", items: [
    { to: "/themes", icon: "bi-stars", label: "Themes" },
  ] },
  { title: "Setup", items: [
    { to: "/accounts", icon: "bi-wallet2", label: "Platform accounts" },
    { to: "/llm", icon: "bi-robot", label: "LLM reviewer" },
    { to: "/real-trading", icon: "bi-exclamation-octagon", label: "Real trading" },
    { to: "/email", icon: "bi-envelope", label: "E-mail", perm: "settings.write" },
    { to: "/backups", icon: "bi-archive", label: "Backups", perm: "settings.write" },
    { to: "/api-keys", icon: "bi-plug", label: "API keys" },
    // Trading statements for everyone (R30); the admin actions on the page stay admin only.
    { to: "/system", icon: "bi-gear", label: "System" },
  ] },
  { title: "Admin", items: [
    { to: "/users", icon: "bi-people", label: "Users", perm: "users.manage" },
    { to: "/audit", icon: "bi-journal-text", label: "Audit log", perm: "audit.view" },
    { to: "/logs", icon: "bi-terminal", label: "Logs", perm: "audit.view" },
  ] },
];

export function Layout() {
  const { me, can, signOut } = useSession();
  const mode = useMode();
  const app = useAppVersion(); // R71: the build of the code in this page, not only the server's
  const real = mode?.mode === "real";
  const [navOpen, setNavOpen] = useState(false);
  const prefsFailed = usePrefsSaveFailed();
  const endPrefs = usePrefsSignOut();
  const location = useLocation();
  // R72: every card can be collapsed to its title; the choice is a view preference
  const [collapsed, setCollapsed] = usePref<string[]>("tiles.collapsed", [], isKeyList);
  const mainRef = useRef<HTMLElement>(null);
  const collapsedRef = useRef(new Set(collapsed));
  collapsedRef.current = new Set(collapsed);
  const flip = useCallback((key: string) => { if (key) setCollapsed((cur) => toggled(cur, key)); }, [setCollapsed]);
  useEffect(() => {
    const main = mainRef.current;
    if (!main) return;
    const apply = () => applyTiles(main, location.pathname, collapsedRef.current, flip);
    apply();
    // cards come and go as pages load and change: give each new one its toggle
    const mo = new MutationObserver(apply);
    mo.observe(main, { childList: true, subtree: true });
    return () => mo.disconnect();
  }, [location.pathname, flip, collapsed]);
  // The header wraps to two rows on a phone: --head-h follows its real height, so the menu
  // and the side panels start below it.
  const head = useRef<HTMLElement>(null);
  useEffect(() => {
    const el = head.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const root = document.documentElement;
    const ro = new ResizeObserver(() => root.style.setProperty("--head-h", `${Math.ceil(el.getBoundingClientRect().height)}px`));
    ro.observe(el);
    return () => { ro.disconnect(); root.style.removeProperty("--head-h"); };
  }, []);
  return (
    <>
      <header className="app-head" ref={head}>
        <button className="btn btn-sm btn-outline-secondary side-toggle" onClick={() => setNavOpen(!navOpen)} aria-label="Menu"><i className="bi bi-list" /></button>
        <a className="brand" href="/">
          <img src="/logo.svg" alt="" />
          <span className="brand-text">
            <span className="name">cactus<b>trade</b></span>
            {app && (
              <span className="brand-version" title={app.outdated ? `This page runs an older build; the server runs v${app.server.version} · build ${app.server.build}` : "cactusTrade version and build"}>
                {app.build ? `v${app.version} · build ${app.build}` : "older build"}{app.outdated && " ⟳"}
              </span>
            )}
          </span>
        </a>
        <AccountSwitcher />
        <span className="mode-pill" title="The mode of the account you are working on">
          {real ? <><i className="bi bi-exclamation-octagon-fill me-1" />REAL<span className="pill-long"> MONEY</span></> : <><i className="bi bi-mortarboard me-1" />DEMO<span className="pill-long"> · practice money</span></>}
        </span>
        <span className="head-status">
          <TradingLight />
          <ExchangeLights />
        </span>
        <span className="flex-grow-1" />
        {/* R74: shortcuts to the two pages used most, compressed to icons */}
        <nav className="btn-group btn-group-sm head-shortcuts" aria-label="Shortcuts">
          <NavLink to="/" end className={({ isActive }) => "btn btn-outline-secondary" + (isActive ? " active" : "")} title="Dashboard" aria-label="Dashboard">
            <i className="bi bi-speedometer2" />
          </NavLink>
          <NavLink to="/risk" className={({ isActive }) => "btn btn-outline-secondary" + (isActive ? " active" : "")} title="Risk limits" aria-label="Risk limits">
            <i className="bi bi-shield-check" />
          </NavLink>
        </nav>
        <EventsBell />
        {prefsFailed && (
          <span className="text-secondary" role="status" title="Your view choices could not be loaded from or saved to the server just now. They are kept in this browser and saved again shortly.">
            <i className="bi bi-cloud-slash" aria-hidden="true" /><span className="visually-hidden">View choices not saved yet</span>
          </span>
        )}
        <a className="btn btn-sm btn-outline-secondary head-docs" href="/api/docs" title="API documentation (Swagger UI)" aria-label="API documentation"><i className="bi bi-braces" /></a>
        <div className="dropdown">
          <NavLink className="btn btn-sm btn-outline-secondary" to="/account" title="Your account" aria-label={`Your account: ${me?.user.username ?? ""}`}>
            <i className="bi bi-person-circle" /><span className="who ms-1">{me?.user.username} <span className="opacity-75">({me?.user.role})</span></span>
          </NavLink>
        </div>
        <button className="btn btn-sm btn-outline-secondary" onClick={() => void endPrefs().finally(() => void signOut())} title="Sign out" aria-label="Sign out"><i className="bi bi-box-arrow-right" /></button>
      </header>
      {app?.outdated && (
        <div className="alert alert-info rounded-0 border-0 border-bottom d-flex flex-wrap align-items-center gap-2 py-2 mb-0" role="status" aria-label="New version">
          <i className="bi bi-arrow-repeat" aria-hidden="true" />
          <span className="me-auto">
            cactusTrade was updated to <strong>v{app.server.version} · build {app.server.build}</strong> while this page was open
            {app.build && <> (this page still runs build {app.build})</>}. Reload to use the new version.
          </span>
          <button type="button" className="btn btn-sm btn-primary" onClick={() => window.location.reload()}>Reload</button>
        </div>
      )}
      <RealBanner />
      {real && <div className="real-strip">REAL MONEY — orders use your live eToro account</div>}
      <div className="shell">
        <nav className={"side" + (navOpen ? " open" : "")} aria-label="Menu" onClick={() => setNavOpen(false)}>
          {sections.map((s) => {
            const items = s.items.filter((i) => !i.perm || can(i.perm));
            if (items.length === 0) return null;
            return (
              <div key={s.title}>
                <h6>{s.title}</h6>
                {items.map((i) => (
                  <NavLink key={i.to} to={i.to} end={i.end} className={({ isActive }) => (isActive ? "active" : "")}>
                    <i className={"bi " + i.icon} />{i.label}
                  </NavLink>
                ))}
              </div>
            );
          })}
        </nav>
        <main className="main" key={location.pathname} ref={mainRef}>
          <Outlet />
          <div className="main-foot">cactusTrade{app?.build ? ` v${app.version} · build ${app.build}` : ""} · software, not financial advice — trading can lose money.</div>
        </main>
      </div>
    </>
  );
}
