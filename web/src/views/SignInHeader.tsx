// Shared header and look-accent surface helper for signed-out views (Login and PasswordLogin).
// Imported only by those lazy chunks so FIRST_SCREEN_BUDGET stays untouched.
import { useEffect, useMemo, useState, type CSSProperties } from "react";
import { t } from "../i18n";
import { useLookIcon } from "../lib/look-icon";
import { BUILTIN_PERSONA } from "../lib/persona";
import { isDefaultSignInBranding, type SignInIdentity } from "../lib/signin-identity";
import { AppMark } from "../ui/AppMark";
import { cx } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { accentTokens } from "../ui/look";
import { useDark } from "../ui/use-dark";

const MARK_SIZE = 80;
const MARK_RADIUS = 20;

/** CSS custom properties applying the chosen look's WCAG-checked accent tokens to the sign-in shell. */
export function useSignInAccentStyle(identity: SignInIdentity | null): { hasAccent: boolean; style?: CSSProperties } {
  const dark = useDark();
  return useMemo(() => {
    if (!identity?.accent) return { hasAccent: false };
    const tokens = accentTokens(identity.accent)[dark ? "dark" : "light"];
    const style: Record<string, string> = {
      "--accent": tokens["--accent"],
      "--accent-ink": tokens["--accent-ink"],
      "--accent-tint": tokens["--accent-tint"],
      backgroundImage: dark
        ? "radial-gradient(ellipse 68% 36% at 50% 0%, color-mix(in srgb, var(--accent) 16%, transparent), transparent 72%)"
        : "radial-gradient(ellipse 68% 36% at 50% 0%, color-mix(in srgb, var(--accent) 11%, transparent), transparent 72%)",
    };
    return { hasAccent: true, style: style as CSSProperties };
  }, [identity?.accent, dark]);
}

export interface SignInHeaderProps {
  identity: SignInIdentity | null;
  ready: boolean;
  hubName: string;
  host: string;
  address: string;
}

export function SignInHeader({ identity, ready, hubName, host, address }: SignInHeaderProps) {
  const cachedIcon = useLookIcon();
  const dark = useDark();
  const [imgFailed, setImgFailed] = useState(false);

  const customLook = Boolean(identity && identity.look_id !== BUILTIN_PERSONA && identity.avatar_light);
  const exactKey = customLook && identity?.look_rev ? `${identity.look_id}@${identity.look_rev}` : "";
  const liveSrc = customLook && identity ? (dark ? identity.avatar_dark || identity.avatar_light! : identity.avatar_light!) : "";
  const cachedSrc = exactKey && cachedIcon?.key === exactKey ? (dark ? cachedIcon.dark : cachedIcon.light) : "";
  const avatarSrc = cachedSrc || liveSrc;

  useEffect(() => {
    setImgFailed(false);
  }, [avatarSrc]);

  const hubIdentity = hubName || host;
  const hasAccent = Boolean(identity?.accent);
  const avatarRingStyle: CSSProperties = hasAccent
    ? {
        width: MARK_SIZE,
        height: MARK_SIZE,
        boxShadow:
          "0 10px 28px -8px color-mix(in srgb, var(--accent) 34%, transparent), 0 0 0 1px color-mix(in srgb, var(--accent) 24%, transparent)",
      }
    : { width: MARK_SIZE, height: MARK_SIZE };

  let mark: React.ReactNode;
  if (!ready) {
    // Un-injected fresh browser waiting on /api/v1/auth/identity: show cached look if returning, else neutral space-reserving placeholder.
    mark = cachedIcon ? (
      <AppMark size={MARK_SIZE} radius={MARK_SIZE / 2} className="shadow-raised" />
    ) : (
      <span
        aria-hidden
        data-signin-placeholder="mark"
        className="inline-flex shrink-0 rounded-full bg-field shadow-hairline"
        style={{ width: MARK_SIZE, height: MARK_SIZE }}
      />
    );
  } else if (customLook && avatarSrc && !imgFailed) {
    mark = (
      <span
        aria-hidden
        className={cx("relative inline-flex shrink-0 overflow-hidden rounded-full", !hasAccent && "shadow-raised")}
        style={avatarRingStyle}
      >
        <img
          src={avatarSrc}
          alt=""
          draggable={false}
          width={MARK_SIZE}
          height={MARK_SIZE}
          onError={() => setImgFailed(true)}
          className="shrink-0 rounded-full object-cover select-none"
          style={{ width: MARK_SIZE, height: MARK_SIZE }}
        />
      </span>
    );
  } else {
    // Built-in default look (or image error fallback): explicitly render Mochi so stale localStorage from another look never leaks.
    mark = <AppMark size={MARK_SIZE} radius={MARK_RADIUS} look={null} className="shadow-raised" />;
  }

  const titleText = !ready
    ? null
    : isDefaultSignInBranding(identity)
      ? t("login.title")
      : t("login.title_named", { name: identity?.assistant_name || "Persona" });

  return (
    <header className="mb-6 flex flex-col items-center gap-3 text-center">
      {mark}
      <h1 id="login-title" className="min-h-8 text-2xl font-semibold tracking-tight text-ink">
        {titleText ?? <span aria-hidden data-signin-placeholder="title" className="inline-block h-7 w-44 rounded-control bg-field align-middle" />}
      </h1>
      {/* D3: which hub/site this page signs in to. The name is the hub's self-reported one; the authoritative
          address (origin + reverse-proxy BASE) is its own wrapping line and is never truncated. */}
      <div className="flex w-full max-w-full flex-col items-center gap-0.5">
        <p className="max-w-full text-center text-meta leading-relaxed text-ink-2">
          <Icon name="hub" size={14} className="mr-1.5 inline-block align-[-2px] text-ink-3" />
          <span dir="ltr" className="font-semibold text-ink [overflow-wrap:anywhere]">
            {hubIdentity}
          </span>
        </p>
        <p dir="ltr" className="max-w-full break-words font-mono text-submeta leading-relaxed text-ink-3 [overflow-wrap:anywhere]">
          {address}
        </p>
      </div>
    </header>
  );
}
