import { Navigate, Route, Routes, useLocation } from "react-router-dom";
import { Layout } from "./components/Layout";
import { useSession } from "./lib/session";
import { Login } from "./pages/Login";
import { ChangeDefaultPassword } from "./pages/ChangeDefaultPassword";
import { Dashboard } from "./pages/Dashboard";
import { Users } from "./pages/Users";
import { ApiKeys } from "./pages/ApiKeys";
import { Audit } from "./pages/Audit";
import { Logs } from "./pages/Logs";
import { Watchlist } from "./pages/Watchlist";
import { CryptoWatchlist } from "./pages/CryptoWatchlist";
import { Accounts } from "./pages/Accounts";
import { Themes } from "./pages/Themes";
import { System } from "./pages/System";
import { RiskLimits } from "./pages/RiskLimits";
import { Exchanges } from "./pages/Exchanges";
import { LlmReviewer } from "./pages/LlmReviewer";
import { ModeProvider } from "./lib/mode";
import { Account } from "./pages/Account";
import { Email } from "./pages/Email";
import { ResetPassword } from "./pages/ResetPassword";
import { Overview } from "./pages/Overview";
import { Orders } from "./pages/Orders";
import { DecisionLog } from "./pages/DecisionLog";
import { History } from "./pages/History";
import { Analysis } from "./pages/Analysis";
import { RealTrading } from "./pages/RealTrading";
import { Knowledge } from "./pages/Knowledge";
import { Backups } from "./pages/Backups";
import { PrefsProvider } from "./lib/prefs";

export function App() {
  const { me, loading } = useSession();
  const location = useLocation();
  if (location.pathname === "/reset-password") return <ResetPassword />;
  if (location.pathname === "/activate") return <ResetPassword mode="activate" />;
  if (loading) return <div className="p-5 text-center text-secondary">Loading…</div>;
  if (!me) return <Login />;
  // The built-in admin/admin must choose a new password before anything else. The page is
  // outside the Layout, so it shows the real-money banner itself (OD27).
  if (me.user.mustChangePassword) return <ModeProvider><ChangeDefaultPassword /></ModeProvider>;
  // R50: the user's view preferences are loaded before any page renders.
  return (
    <ModeProvider>
    <PrefsProvider key={me.user.id} userId={me.user.id}>
    <Routes>
      <Route element={<Layout />}>
        <Route path="risk" element={<RiskLimits />} />
        <Route path="exchanges" element={<Exchanges />} />
        <Route path="llm" element={<LlmReviewer />} />
        <Route path="email" element={<Email />} />
        <Route path="backups" element={<Backups />} />
        <Route path="system" element={<System />} />
        <Route index element={<Dashboard />} />
        <Route path="overview" element={<Overview />} />
        <Route path="watchlist" element={<Watchlist />} />
        <Route path="crypto-watchlist" element={<CryptoWatchlist />} />
        <Route path="orders" element={<Orders />} />
        <Route path="decisions" element={<DecisionLog />} />
        <Route path="history" element={<History />} />
        <Route path="analysis" element={<Analysis />} />
        <Route path="knowledge" element={<Knowledge />} />
        <Route path="accounts" element={<Accounts />} />
        <Route path="real-trading" element={<RealTrading />} />
        <Route path="themes" element={<Themes />} />
        <Route path="credentials" element={<Navigate to="/accounts" replace />} />
        <Route path="users" element={<Users />} />
        <Route path="api-keys" element={<ApiKeys />} />
        <Route path="audit" element={<Audit />} />
        <Route path="logs" element={<Logs />} />
        <Route path="account" element={<Account />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Route>
    </Routes>
    </PrefsProvider>
    </ModeProvider>
  );
}
