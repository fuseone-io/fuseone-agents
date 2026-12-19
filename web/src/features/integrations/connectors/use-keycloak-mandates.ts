import { useFormContext, useWatch } from "react-hook-form";
import {
  useKeycloakMandatePreview,
  type ConnectorInstance,
  type ConnectorInstanceKey,
  type ConnectorKeycloakMandates,
} from "@/features/integrations/api";
import { connectorInstanceName } from "@/features/integrations/connectors/connector-instance-model";
import type { KeycloakInstanceValues } from "@/features/integrations/connectors/keycloak-instance-model";
import { useSettled } from "@/hooks/use-settled";

export type KeycloakMandateReading = {
  counts?: ConnectorKeycloakMandates;
  /** The count was asked for and could not be read: never shown as zero. */
  failed: boolean;
  /** Counted for a name and scope not saved yet. */
  prospective: boolean;
};

/**
 * The standing approvals that reach this instance's managed list (NT-021).
 *
 * A stored instance's count came with its detail. A new one has none stored,
 * but a mandate is bound to a tool id and outlives a removed instance: a name
 * used before in this scope brings its mandates back on save. So a new
 * instance asks for the name and scope being typed, once the typing settles.
 */
export function useKeycloakMandates(
  stored: ConnectorInstance | null,
  detail: ConnectorKeycloakMandates | undefined,
): KeycloakMandateReading {
  const { control } = useFormContext<KeycloakInstanceValues>();
  const [name, scopeKind, company, area] = useWatch({
    control,
    name: ["name", "scopeKind", "company", "area"],
  });
  const typed = stored ? "" : keyText(prospectiveKey(name, scopeKind, company, area));
  // A string, so an unchanged key is the same value between renders.
  const settled = useSettled(typed, 400);
  const preview = useKeycloakMandatePreview(
    settled ? (JSON.parse(settled) as ConnectorInstanceKey) : undefined,
  );
  if (stored) return { counts: detail, failed: false, prospective: false };
  // A count read for a name still being changed is not this name's. Nor is
  // one kept from an earlier read while a fresh one runs, waits offline
  // (paused, which is not fetching) or after it failed: TanStack keeps the
  // last data through all three. Only a read that answered and is idle counts.
  const current = typed !== "" && settled === typed;
  const fresh = current && preview.isSuccess && preview.fetchStatus === "idle";
  return {
    counts: fresh ? preview.data : undefined,
    failed: current && preview.isError,
    prospective: true,
  };
}

function keyText(key: ConnectorInstanceKey | undefined): string {
  return key ? JSON.stringify(key) : "";
}

// The key a save would store the instance under, or nothing while the name or
// the scope is not one an instance could have.
function prospectiveKey(
  name: string,
  scopeKind: KeycloakInstanceValues["scopeKind"],
  company: string,
  area: string,
): ConnectorInstanceKey | undefined {
  // The name as the form's schema checks it, untrimmed: a name the form
  // refuses is not one a save could store.
  if (!connectorInstanceName.test(name)) return undefined;
  if (scopeKind === "installation") return { name, scopeKind };
  if (company.trim() === "") return undefined;
  if (scopeKind === "company") return { name, scopeKind, company: company.trim() };
  if (area.trim() === "") return undefined;
  return { name, scopeKind, company: company.trim(), area: area.trim() };
}
