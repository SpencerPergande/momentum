import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { Transport } from "@connectrpc/connect";
import { useState } from "react";
import { friendlyError, TransportProvider } from "./api/clients";
import { useCurrentUser } from "./auth";
import { Redirect, useLocation } from "./router";
import { Home } from "./screens/Home";
import { Me } from "./screens/Me";
import { Invite } from "./screens/Invite";
import { Landing } from "./screens/Landing";
import { PickFirst } from "./screens/PickFirst";
import { SetTempo } from "./screens/SetTempo";

export function App({ transport, devAuth }: { transport: Transport; devAuth?: boolean }) {
  const [queryClient] = useState(
    () => new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false } } }),
  );
  return (
    <TransportProvider transport={transport}>
      <QueryClientProvider client={queryClient}>
        <Routes devAuth={devAuth} />
      </QueryClientProvider>
    </TransportProvider>
  );
}

/** Invite links: /i/<code>, and /join/<code> as an alias. */
const invitePath = /^\/(?:i|join)\/([^/]+)\/?$/;

function Routes({ devAuth }: { devAuth?: boolean }) {
  const { pathname, search } = useLocation();
  const me = useCurrentUser();

  if (me.isPending) {
    return (
      <div className="screen">
        <main className="screen-main" aria-busy="true">
          <p className="muted">Opening Momentum…</p>
        </main>
      </div>
    );
  }
  if (me.isError) {
    return (
      <div className="screen">
        <main className="screen-main">
          <p role="alert" className="alert">
            {friendlyError(me.error)}
          </p>
          <button type="button" className="btn" onClick={() => void me.refetch()}>
            Try again
          </button>
        </main>
      </div>
    );
  }
  const user = me.data;

  const invite = invitePath.exec(pathname);
  if (invite) return <Invite code={decodeURIComponent(invite[1]!)} user={user} devAuth={devAuth} />;

  if (!user) {
    if (pathname !== "/") return <Redirect to="/" />;
    return <Landing devAuth={devAuth} />;
  }

  switch (pathname) {
    case "/":
      return <Home user={user} />;
    case "/me":
      return <Me user={user} />;
    case "/first":
      return <PickFirst />;
    case "/new":
      return <SetTempo key={search.get("t") ?? ""} templateId={search.get("t")} fromFirst={search.has("first")} />;
    default:
      return <Redirect to="/" />;
  }
}
