import { useEffect, useState } from "react";
import { BASE } from "./base";

// Whether the admin page answers this browser (#21792). Outside admin.access the hub hands every /admin page path to
// the web client and every /api/v1/admin path to the app API, so the admin page does not exist from here
// (docs/operations/admin.md "Access scope"); a link to it would land on the web client's "page not found". The admin
// page's own open GET /api/v1/admin/state tells the two apart: in scope it answers its state (password_set among it),
// out of scope the app API answers 401 / 404. Asked once per page load: the scope rarely changes while a page is open.

let asked: Promise<boolean> | null = null;

async function ask(fetcher: typeof fetch): Promise<boolean> {
  try {
    const res = await fetcher(`${BASE}/api/v1/admin/state`, { credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" } });
    if (!res.ok) return false;
    const body: unknown = await res.json();
    return typeof body === "object" && body !== null && typeof (body as { password_set?: unknown }).password_set === "boolean";
  } catch {
    return false;
  }
}

/** Whether the admin page can be opened from this browser; one request per page load. */
export function adminReachable(fetcher: typeof fetch = fetch): Promise<boolean> {
  asked ??= ask(fetcher);
  return asked;
}

/** adminReachable for a component: undefined until the hub has answered. */
export function useAdminReachable(): boolean | undefined {
  const [reach, setReach] = useState<boolean | undefined>(undefined);
  useEffect(() => {
    let live = true;
    void adminReachable().then((ok) => { if (live) setReach(ok); });
    return () => { live = false; };
  }, []);
  return reach;
}

/** Tests: forget the answer. */
export function resetAdminReachForTest() {
  asked = null;
}
