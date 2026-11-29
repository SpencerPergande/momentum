import { useSignOut } from "../auth";
import { Nav } from "../components/Map";
import type { User } from "../gen/momentum/identity/v1/user_pb";

/** Me is minimal for now: who is signed in, and sign out. */
export function Me({ user }: { user: User }) {
  const signOut = useSignOut();
  return (
    <div className="screen">
      <main className="screen-main">
        <h1 className="title">Me</h1>
        <div className="stack">
          <p>{user.name || user.email}</p>
          {user.name && <p className="small muted">{user.email}</p>}
        </div>
        <button type="button" className="btn" onClick={() => void signOut()}>
          Sign out
        </button>
      </main>
      <Nav current="me" />
    </div>
  );
}
