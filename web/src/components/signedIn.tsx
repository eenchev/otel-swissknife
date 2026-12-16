// The signed-in user and a sign-out link, when UI auth is on.
import type { JSX } from "preact";
import { useEffect, useState } from "preact/hooks";

interface Me {
  user: string;
  method: string;
}

export async function fetchMe(): Promise<Me | null> {
  const res = await fetch("/auth/me");
  if (!res.ok || !res.headers.get("Content-Type")?.includes("json")) {
    return null;
  }
  return (await res.json()) as Me;
}

export function SignedIn(): JSX.Element | null {
  const [me, setMe] = useState<Me | null>(null);
  useEffect(() => {
    fetchMe().then(setMe, () => {
      setMe(null);
    });
  }, []);
  if (!me) {
    return null;
  }
  return (
    <span class="small" title={`Signed in with ${me.method}`}>
      {me.user}
      {me.method === "oidc" && (
        <>
          {" · "}
          <a href="/auth/logout">Sign out</a>
        </>
      )}
    </span>
  );
}
