import { useMutation } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { friendlyError, requestId, timeZone, useClient } from "../api/clients";
import { useDevAuthAvailable, useSignedIn } from "../auth";
import { DevAuthService } from "../gen/momentum/dev/v1/dev_auth_service_pb";

const testUserPattern = /^[a-z0-9-]{1,40}$/;

/**
 * SignInPanel is the sign-in block of the landing and invite screens:
 * Continue with Google (shown, but off until the OAuth client exists) and,
 * in dev, a Dev sign-in form.
 */
export function SignInPanel({ inviteCode = "", devAuth }: { inviteCode?: string; devAuth?: boolean }) {
  const showDev = useDevAuthAvailable(devAuth);
  const noteId = useId();
  return (
    <div className="stack" style={{ gap: 12 }}>
      <button type="button" className="btn" disabled aria-describedby={noteId}>
        <span className="google-mark" aria-hidden="true">
          G
        </span>
        Continue with Google
      </button>
      <p id={noteId} className="small muted center">
        Coming soon. Google sign-in opens once Momentum is ready for it.
      </p>
      <p className="small muted center">New here or coming back, this one button does both.</p>
      {showDev && <DevSignInForm inviteCode={inviteCode} />}
      <p className="small muted center">
        By continuing, we agree together to the <a href="/terms">Terms</a> and <a href="/privacy">Privacy Policy</a>.
      </p>
    </div>
  );
}

export function DevSignInForm({ inviteCode }: { inviteCode: string }) {
  const dev = useClient(DevAuthService);
  const signedIn = useSignedIn();
  const [testUser, setTestUser] = useState("");
  const [touched, setTouched] = useState(false);
  const inputId = useId();
  const errorId = useId();
  const value = testUser.trim().toLowerCase();
  const invalid = !testUserPattern.test(value);

  const signIn = useMutation({
    mutationFn: () =>
      dev.devSignIn({ requestId: requestId(), testUser: value, timezone: timeZone(), inviteCode }),
    onSuccess: signedIn,
  });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (invalid || signIn.isPending) return;
    signIn.mutate();
  };

  const fieldError = touched && invalid ? "Use lowercase letters, digits and dashes, up to 40." : "";

  return (
    <form className="dev-box" onSubmit={submit} noValidate aria-label="Dev sign-in">
      <p className="small muted">Dev build only: sign in as a named test user.</p>
      <label className="field" htmlFor={inputId}>
        Test user
      </label>
      <input
        id={inputId}
        className="input"
        name="test-user"
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        placeholder="priya"
        value={testUser}
        onChange={(e) => setTestUser(e.target.value)}
        aria-invalid={fieldError ? true : undefined}
        aria-describedby={fieldError ? errorId : undefined}
      />
      {fieldError && (
        <p id={errorId} className="error">
          {fieldError}
        </p>
      )}
      {signIn.isError && (
        <p role="alert" className="alert">
          {friendlyError(signIn.error)}
        </p>
      )}
      <button type="submit" className="btn btn-primary" disabled={signIn.isPending}>
        {signIn.isPending ? "Signing in…" : "Dev sign-in"}
      </button>
    </form>
  );
}
