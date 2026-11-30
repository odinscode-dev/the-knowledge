import { inject } from "@angular/core";
import { type CanActivateFn, Router } from "@angular/router";
import { Session } from "./api/session";

// inject() works only before the first await of a guard.

/** Pages after signing in. Without a session to the login page, with the page as `next`. */
export const signedIn: CanActivateFn = async (_route, state) => {
  const router = inject(Router);
  const session = inject(Session);
  const toLogin = router.createUrlTree(["/login"], { queryParams: { next: state.url } });
  try {
    const auth = await session.ensure();
    if (auth === null) return toLogin;
    if (auth.must_change_password) return router.createUrlTree(["/password"]);
    return true;
  } catch {
    // No answer from the server: the login page says so, instead of a blank page.
    return toLogin;
  }
};

/** The password page needs a session. */
export const hasSession: CanActivateFn = async () => {
  const router = inject(Router);
  const auth = await inject(Session)
    .ensure()
    .catch(() => null);
  return auth === null ? router.createUrlTree(["/login"]) : true;
};

/** Signed in already: the login page leads on. */
export const signedOut: CanActivateFn = async () => {
  const router = inject(Router);
  const auth = await inject(Session)
    .ensure()
    .catch(() => null);
  if (auth === null) return true;
  return router.createUrlTree([auth.must_change_password ? "/password" : "/"]);
};

/** A page only some roles may open; the backend enforces the same boundary. */
export function allowed(test: (session: Session) => boolean): CanActivateFn {
  return () => {
    const router = inject(Router);
    return test(inject(Session)) ? true : router.createUrlTree(["/search"]);
  };
}
