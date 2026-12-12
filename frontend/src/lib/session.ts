// The session token issued by the server at sign-in. The server derives the
// operator's identity from it; the client never asserts who it is.
const KEY = "mpc.session";

let memory: string | undefined;

export function getToken(): string | undefined {
  try {
    return localStorage.getItem(KEY) ?? memory;
  } catch {
    return memory;
  }
}

export function setToken(token: string | undefined): void {
  memory = token;
  try {
    if (token) localStorage.setItem(KEY, token);
    else localStorage.removeItem(KEY);
  } catch {
    // Storage unavailable: keep it in memory for this tab.
  }
}
