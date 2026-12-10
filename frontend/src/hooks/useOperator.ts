import { useCallback, useState } from "react";

const KEY = "mpc.operator";

function read(): string {
  try {
    return localStorage.getItem(KEY) ?? "alice";
  } catch {
    return "alice";
  }
}

/**
 * The operator's name, remembered per browser. This demo has no login. In
 * production the identity would come from SSO, and the backend would read it
 * from the session.
 */
export function useOperator(): [string, (name: string) => void] {
  const [name, setName] = useState(read);
  const update = useCallback((n: string) => {
    setName(n);
    try {
      localStorage.setItem(KEY, n);
    } catch {
      // Storage unavailable (private mode); keep it in memory only.
    }
  }, []);
  return [name, update];
}
