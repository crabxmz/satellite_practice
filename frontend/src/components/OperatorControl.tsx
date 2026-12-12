import { useState } from "react";
import type { SessionState } from "../hooks/useSession";

/**
 * Sign-in in the header. With authentication on, switching operator means
 * signing in as that person: the server, not the browser, decides who
 * approves.
 */
export function OperatorControl({ session }: { session: SessionState }) {
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string>();
  const [open, setOpen] = useState(false);

  if (!session.authEnabled) {
    return (
      <label className="operator">
        Operator
        <input
          value={session.operator}
          onChange={(e) => session.setLocalOperator(e.target.value.trim())}
          id="operator-input"
          size={8}
          aria-label="Operator name"
        />
      </label>
    );
  }

  const showForm = !session.operator || open;
  const account = user || session.accounts.find((a) => a !== session.operator) || session.accounts[0] || "";
  return (
    <div className="operator signin">
      {session.operator && (
        <span className="who" aria-label="Signed in operator">
          👤 <strong>{session.operator}</strong>
        </span>
      )}
      {showForm ? (
        <form
          className="signin-form"
          onSubmit={async (e) => {
            e.preventDefault();
            setError(undefined);
            try {
              await session.login(account, password);
              setPassword("");
              setOpen(false);
            } catch (err) {
              setError((err as Error).message);
            }
          }}
        >
          <select id="operator-input" aria-label="Sign in as" value={account} onChange={(e) => setUser(e.target.value)}>
            {session.accounts.map((a) => (
              <option key={a} value={a}>
                {a}
              </option>
            ))}
          </select>
          <input
            type="password"
            aria-label="Password"
            placeholder="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            size={8}
            title="Demo accounts: the password is the username"
          />
          <button type="submit" className="btn small primary">
            Sign in
          </button>
          {session.operator && (
            <button type="button" className="btn small" onClick={() => setOpen(false)}>
              Cancel
            </button>
          )}
          {error && (
            <span className="signin-error" role="alert">
              {error}
            </span>
          )}
        </form>
      ) : (
        <>
          <button
            type="button"
            className="btn small"
            id="operator-input"
            onClick={() => {
              setOpen(true);
              setTimeout(() => document.getElementById("operator-input")?.focus(), 0);
            }}
          >
            Switch
          </button>
          <button type="button" className="btn small" onClick={() => void session.logout()}>
            Sign out
          </button>
        </>
      )}
    </div>
  );
}
