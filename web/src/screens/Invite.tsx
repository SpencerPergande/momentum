import { Code } from "@connectrpc/connect";
import { useQuery } from "@tanstack/react-query";
import { errorCode, friendlyError, useClient } from "../api/clients";
import { Brand, Icon } from "../components/Icon";
import type { User } from "../gen/momentum/identity/v1/user_pb";
import { InviteStatus, type InviteRhythm } from "../gen/momentum/rhythm/v1/invite_pb";
import { RhythmService } from "../gen/momentum/rhythm/v1/rhythm_service_pb";
import { KeepRule } from "../gen/momentum/rhythm/v1/tempo_pb";
import { Link, Redirect } from "../router";
import { formatAmount } from "../rhythms/tempo";
import { SignInPanel } from "./SignIn";

const codePattern = /^[A-Za-z0-9_-]{6,64}$/;

/**
 * Invite is where an invite link lands (workflow 8). It checks the invite,
 * then whether the visitor is signed in, then whether they are already a
 * member. The join screen itself comes with shared rhythms (workflow 7).
 */
export function Invite({ code, user, devAuth }: { code: string; user: User | null; devAuth?: boolean }) {
  const rhythms = useClient(RhythmService);
  const valid = codePattern.test(code);
  const resolve = useQuery({
    queryKey: ["invite", code, user?.id ?? ""],
    enabled: valid,
    retry: false,
    queryFn: () => rhythms.resolveInvite({ code }),
  });

  let body;
  if (!valid || (resolve.isError && errorCode(resolve.error) === Code.NotFound)) {
    body = <Notice title="This invite link does not lead anywhere." text="Check the link, or ask for a new one." />;
  } else if (resolve.isPending) {
    body = <p className="muted">Opening the invite…</p>;
  } else if (resolve.isError) {
    body = (
      <p role="alert" className="alert">
        {friendlyError(resolve.error)}
      </p>
    );
  } else {
    const { preview, alreadyMember } = resolve.data;
    const starter = preview?.starterName || "the starter";
    if (alreadyMember) return <Redirect to="/" />;
    if (preview?.status === InviteStatus.TURNED_OFF) {
      body = <Notice title={`This invite is turned off. Ask ${starter} for a new link.`} />;
    } else if (preview?.status === InviteStatus.RHYTHM_ENDED) {
      body = <Notice title="This rhythm has ended." text={`Ask ${starter} about the next one.`} />;
    } else if (preview?.rhythm) {
      body = (
        <>
          <InviteCard starterName={preview.starterName} rhythm={preview.rhythm} />
          {user ? (
            <div className="stack">
              <h2 className="title" style={{ fontSize: 22 }}>
                Joining opens soon
              </h2>
              <p className="lead" style={{ fontSize: 15 }}>
                Shared rhythms arrive in the next update. Keep this link, and it will lead straight to the join
                screen.
              </p>
              <Link to="/" className="btn">
                Go to the map
              </Link>
            </div>
          ) : (
            <>
              <div className="stack">
                <h2 className="title" style={{ fontSize: 22 }}>
                  Sign in to join
                </h2>
                <p className="lead" style={{ fontSize: 15 }}>
                  Momentum keeps a rhythm going with small steps every day. After signing in, we show the tempo and
                  the sharing choices before joining.
                </p>
              </div>
              <SignInPanel inviteCode={code} devAuth={devAuth} />
            </>
          )}
        </>
      );
    }
  }

  return (
    <div className="screen">
      <main className="screen-main">
        <Brand />
        {body}
      </main>
    </div>
  );
}

function Notice({ title, text }: { title: string; text?: string }) {
  return (
    <div className="stack">
      <h1 className="title" style={{ fontSize: 24 }}>
        {title}
      </h1>
      {text && <p className="lead">{text}</p>}
      <Link to="/" className="btn" style={{ marginTop: 12 }}>
        Open Momentum
      </Link>
    </div>
  );
}

const avatarColors = ["#7C3AED", "#B45309", "#1D4ED8", "#BE185D", "#0B7A64"];

function InviteCard({ starterName, rhythm }: { starterName: string; rhythm: InviteRhythm }) {
  const names = rhythm.members.map((m) => m.name || "A former member");
  const shown = names.slice(0, 2);
  const others = names.length - shown.length;
  const whoIsIn =
    names.length === 0
      ? ""
      : others > 0
        ? `${shown.join(", ")}, and ${others} other${others === 1 ? "" : "s"} are in`
        : `${shown.join(" and ")} ${names.length === 1 ? "is" : "are"} in`;
  const daysLeft = rhythm.endsOn && rhythm.daysLeft > 0 ? `${rhythm.daysLeft} day${rhythm.daysLeft === 1 ? "" : "s"} left` : "";
  return (
    <article className="invite-card" aria-labelledby="invite-title">
      <div className="avatars" aria-hidden="true">
        {rhythm.members.slice(0, 5).map((m, i) =>
          m.avatarUrl ? (
            <img key={i} className="avatar" src={m.avatarUrl} alt="" />
          ) : (
            <span key={i} className="avatar" style={{ background: avatarColors[i % avatarColors.length] }}>
              {(m.name || "?")[0]}
            </span>
          ),
        )}
      </div>
      <p className="faint">{starterName ? `${starterName} sent an invite to a rhythm` : "An invite to a rhythm"}</p>
      <h1 id="invite-title" className="title" style={{ display: "flex", gap: 8, alignItems: "center" }}>
        <Icon name={rhythm.icon} size={26} />
        {rhythm.name}
      </h1>
      <p style={{ fontSize: 16 }}>{ruleSentence(rhythm)}</p>
      {(whoIsIn || daysLeft) && <p className="faint">{[whoIsIn, daysLeft].filter(Boolean).join(" · ")}</p>}
    </article>
  );
}

/** ruleSentence is the rhythm's rule in one sentence. */
export function ruleSentence(r: InviteRhythm): string {
  const steady = r.keepRule === KeepRule.STEADY_OR_MORE;
  const what = steady
    ? r.unit
      ? `At least ${formatAmount(r.steadyAmount)} ${r.unit}`
      : "A Steady step or more"
    : "Any step";
  const until = r.endsOn
    ? ` until ${new Date(r.endsOn.year, r.endsOn.month - 1, r.endsOn.day).toLocaleDateString(undefined, { month: "long", day: "numeric" })}`
    : "";
  const small = r.smallStepText ? ` Small step: ${r.smallStepText}.` : "";
  return `${what} every day${until}.${small}`;
}
