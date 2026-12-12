import { useCallback, useEffect, useState } from "react";
import { api } from "../api/client";
import { getToken, setToken } from "../lib/session";
import { useOperator } from "./useOperator";

export interface SessionState {
  /** The operator the server recognises (from the session token). */
  operator: string;
  authEnabled: boolean;
  accounts: string[];
  loaded: boolean;
  login: (username: string, password: string) => Promise<void>;
  logout: () => Promise<void>;
  /** Only used when the server runs without authentication (development). */
  setLocalOperator: (name: string) => void;
}

/**
 * Operator identity. With authentication on, it comes from the server
 * session, so four-eyes approval cannot be bypassed by typing another
 * name. With authentication off (local development), it falls back to a
 * self-declared name.
 */
export function useSession(): SessionState {
  const [local, setLocal] = useOperator();
  const [state, setState] = useState({ operator: "", authEnabled: false, accounts: [] as string[], loaded: false });

  const refresh = useCallback(async () => {
    try {
      const s = await api.session();
      if (s.authEnabled && !s.operator && getToken()) setToken(undefined); // expired or server restarted
      setState({ operator: s.operator, authEnabled: s.authEnabled, accounts: s.accounts ?? [], loaded: true });
    } catch {
      setState((st) => ({ ...st, loaded: true }));
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const login = useCallback(
    async (username: string, password: string) => {
      const res = await api.login(username, password);
      setToken(res.token);
      await refresh();
    },
    [refresh],
  );

  const logout = useCallback(async () => {
    try {
      await api.logout();
    } catch {
      // Signing out locally is enough if the server is unreachable.
    }
    setToken(undefined);
    await refresh();
  }, [refresh]);

  return {
    operator: state.authEnabled ? state.operator : local,
    authEnabled: state.authEnabled,
    accounts: state.accounts,
    loaded: state.loaded,
    login,
    logout,
    setLocalOperator: setLocal,
  };
}
