import type { DescService } from "@bufbuild/protobuf";
import { Code, ConnectError, createClient, type Client, type Transport } from "@connectrpc/connect";
import { createContext, useContext, useMemo, type ReactNode } from "react";

const TransportContext = createContext<Transport | null>(null);

export function TransportProvider({ transport, children }: { transport: Transport; children: ReactNode }) {
  return <TransportContext.Provider value={transport}>{children}</TransportContext.Provider>;
}

/** useClient returns a Connect client for service on the app's transport. */
export function useClient<T extends DescService>(service: T): Client<T> {
  const transport = useContext(TransportContext);
  if (!transport) throw new Error("useClient needs a TransportProvider");
  return useMemo(() => createClient(service, transport), [service, transport]);
}

/** requestId makes the client key that makes a write safe to retry. */
export function requestId(): string {
  return crypto.randomUUID();
}

/** timeZone is the phone's IANA time zone. */
export function timeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
}

export function errorCode(e: unknown): Code {
  return ConnectError.from(e).code;
}

/** friendlyError turns an RPC failure into one plain sentence for the screen. */
export function friendlyError(e: unknown): string {
  switch (errorCode(e)) {
    case Code.Unavailable:
    case Code.DeadlineExceeded:
      return "We could not reach Momentum. Check the connection and try again.";
    case Code.Unauthenticated:
      return "The session ended. Sign in again to keep going.";
    case Code.FailedPrecondition:
      return "That is not possible right now. Close this and try again.";
    case Code.ResourceExhausted:
      return "That is the most we can hold right now.";
    case Code.InvalidArgument:
      return "Something in the form needs a second look.";
    default:
      return "Something went wrong on our side. Try again in a moment.";
  }
}
