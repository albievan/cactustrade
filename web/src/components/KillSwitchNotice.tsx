import { useCallback, useEffect, useState } from "react";
import { api, type AgentCard } from "../lib/api";
import { durationText } from "./StateSince";

// KillExplanation says why an account's kill switch is on, in plain English with the figures
// the server recorded when it tripped (R102; owner, 2026-12-06: "i need to know why and it needs
// to be on the dashboard in plain english with facts"). Display only: the server writes the text.
export function KillExplanation({ reason, detail, at, now = Date.now() }: {
  reason?: string; detail?: string; at?: string; now?: number;
}) {
  return (
    <>
      <p className="mb-1">
        <strong>Kill switch on</strong>
        {at && <> since <span title={new Date(at).toLocaleString()}>{new Date(at).toLocaleString()}</span> ({durationText(now - new Date(at).getTime())} ago)</>}.
        {" "}{reason || "No reason was recorded."}
      </p>
      {detail && <p className="mb-1" data-testid="kill-detail">{detail}</p>}
      <p className="mb-0">
        While it is on, no new orders are placed on this account; the positions cactusTrade opened are closed and its pending
        orders cancelled. An admin turns it off with <em>Reset kill switch</em> on the Dashboard while this account is selected;
        the reset takes the account's value now as its new highest value.
      </p>
    </>
  );
}

// KillSwitchNotice lists, at the top of the Dashboard, every account whose kill switch is on,
// each with its explanation, whichever account is selected. Nothing when none is on.
export function KillSwitchNotice() {
  const [cards, setCards] = useState<AgentCard[]>([]);
  const load = useCallback(() => { api.agents().then(setCards).catch(() => undefined); }, []);
  useEffect(() => {
    load();
    const t = window.setInterval(() => { if (!document.hidden) load(); }, 20_000);
    return () => window.clearInterval(t);
  }, [load]);
  const killed = cards.filter((c) => c.killed);
  if (killed.length === 0) return null;
  return (
    <section className="mb-3" aria-label="Kill switches on">
      {killed.map((c) => (
        <div key={c.account.id} className="alert alert-danger small mb-2" role="alert">
          <div className="fw-semibold mb-1">
            <i className="bi bi-sign-stop me-1" />{c.account.name}{" "}
            <span className={"badge " + (c.account.mode === "real" ? "text-bg-danger" : "text-bg-info")}>{c.account.mode === "real" ? "real" : "demo"}</span>
          </div>
          <KillExplanation reason={c.killReason} detail={c.killDetail} at={c.killedAt} />
        </div>
      ))}
    </section>
  );
}
