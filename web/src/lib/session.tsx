import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import { api, ApiError, onSignedOut, type Me } from "./api";

interface SessionValue {
  me: Me | null;
  loading: boolean;
  // expired: the session ended while signed in (a 401 from the server), so the sign-in page
  // says why; cleared by the next sign-in.
  expired: boolean;
  refresh: () => Promise<void>;
  can: (permission: string) => boolean;
  signOut: () => Promise<void>;
}

const SessionContext = createContext<SessionValue | null>(null);

export function SessionProvider({ children }: { children: ReactNode }) {
  const [me, setMe] = useState<Me | null>(null);
  const [loading, setLoading] = useState(true);
  const [expired, setExpired] = useState(false);
  const refresh = useCallback(async () => {
    try {
      setMe(await api.me());
      setExpired(false);
    } catch (e) {
      if (!(e instanceof ApiError) || e.status !== 401) console.error(e);
      setMe(null);
    } finally {
      setLoading(false);
    }
  }, []);
  useEffect(() => {
    void refresh();
  }, [refresh]);
  useEffect(() => onSignedOut(() => {
    setMe((cur) => {
      if (cur !== null) setExpired(true);
      return null;
    });
  }), []);
  const signOut = useCallback(async () => {
    await api.logout().catch(() => undefined);
    setExpired(false);
    setMe(null);
  }, []);
  const can = useCallback((p: string) => !!me?.permissions.includes(p), [me]);
  return <SessionContext.Provider value={{ me, loading, expired, refresh, can, signOut }}>{children}</SessionContext.Provider>;
}

export function useSession(): SessionValue {
  const v = useContext(SessionContext);
  if (!v) throw new Error("useSession outside SessionProvider");
  return v;
}

// useCan is the session's permission check, or "no" outside a SessionProvider (a component
// that only hides a form the server would refuse anyway).
export function useCan(): (p: string) => boolean {
  const v = useContext(SessionContext);
  return v?.can ?? (() => false);
}
