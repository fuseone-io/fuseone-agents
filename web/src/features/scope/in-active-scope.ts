import { useActiveScope, type Scope } from "@/features/scope/active-scope";

const INSTALLATION = "*";

/** Where something is stored: the installation, a company, or one of its areas. */
export interface Stored {
  scopeKind?: "installation" | "company" | "area";
  company?: string;
  area?: string;
  /** The company's areas it is also shared with, as far as the reader is told (NT-020). */
  sharedWith?: string[];
}

/**
 * Whether something stored at a scope shows under the scope the console is
 * reading. The lists that hold such things (servers, connections) come back
 * whole, with everything the caller reaches, and narrow here as every other
 * screen narrows through its request.
 *
 * A scope shows what it reaches: its own, and what it inherits from its
 * company and the installation; a company also shows what its areas keep, as
 * a company's filter does for runs. Never a sibling area's, unless it is
 * shared with the chosen one, which then uses it. A row that names no scope
 * predates scopes and is the installation's.
 */
export function inActiveScope(row: Stored, active: Scope): boolean {
  if (active.company === "" || active.company === INSTALLATION) return true;
  const kind = row.scopeKind ?? "installation";
  if (kind === "installation") return true;
  if (row.company !== active.company) return false;
  if (kind === "company" || active.area === "") return true;
  return row.area === active.area || (row.sharedWith ?? []).includes(active.area);
}

/**
 * Whether a row shows under the chosen area only because it is shared with
 * it (NT-020). There it is read-only, whoever reads it: the area uses the
 * tools, and the row is changed from where it is stored.
 */
export function sharedInto(row: Stored, active: Scope): boolean {
  return (
    row.scopeKind === "area" &&
    active.area !== "" &&
    row.company === active.company &&
    row.area !== active.area &&
    (row.sharedWith ?? []).includes(active.area)
  );
}

/** The rows the scope the console is reading shows, in the order given. */
export function useInActiveScope<T extends Stored>(rows: T[]): T[] {
  const company = useActiveScope((s) => s.company);
  const area = useActiveScope((s) => s.area);
  return rows.filter((row) => inActiveScope(row, { company, area }));
}
