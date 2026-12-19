import { Pencil } from "lucide-react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { RevisedRemoveButton } from "@/components/shared/revised-remove-button";
import {
  integrationKeys,
  readConnectorInstance,
  type ConnectorInstance,
} from "@/features/integrations/api";
import { scopeLabel } from "@/features/integrations/scope/scope-label";
import { GraviteeInstanceFacts } from "@/features/integrations/connectors/gravitee-instance-facts";
import { SharedAreasDialog } from "@/features/integrations/connectors/shared-areas-dialog";
import { MoveConnectorDialog } from "@/features/integrations/connectors/move-connector-dialog";
import { listedFrom } from "@/features/integrations/connectors/shared-areas-model";
import { formatRelative } from "@/lib/format";
import { cn } from "@/lib/utils";

export function ConnectorInstanceCard({
  instance,
  shareable = false,
  movable = false,
  onEdit,
  onDelete,
}: {
  instance: ConnectorInstance;
  /** Offers "Areas with access" (NT-020). */
  shareable?: boolean;
  /** Offers the move to another scope: the platform's administration alone (NT-020). */
  movable?: boolean;
  onEdit?: () => void;
  /** Removes the instance under the revision read as its confirmation opened. */
  onDelete?: (etag: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <article className="rounded-lg border bg-background p-3">
      <div className="flex items-start gap-3">
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <h3 className="truncate font-mono text-sm font-medium">
              {instance.name}
            </h3>
            <Badge variant={instance.enabled ? "secondary" : "outline"}>
              {instance.enabled
                ? t("connectors.enabled")
                : t("common.disabled")}
            </Badge>
            {!instance.editable && (
              <Badge variant="outline">{t(listedFrom(instance))}</Badge>
            )}
          </div>
          <p className="mt-1 text-xs text-muted-foreground">
            {t("connectors.instanceSummary", {
              connector: instance.connector,
              scope: scopeLabel(instance, t),
            })}
          </p>
        </div>
        {shareable && <SharedAreasDialog instance={instance} />}
        {movable && <MoveConnectorDialog instance={instance} />}
        {onEdit && (
          <Button type="button" variant="ghost" size="icon" onClick={onEdit}>
            <Pencil className="size-4" aria-hidden />
            <span className="sr-only">{t("common.edit")}</span>
          </Button>
        )}
        {onDelete && (
          <RevisedRemoveButton
            title={t("connectors.removeInstance")}
            description={t("connectors.removeInstanceHint", {
              name: instance.name,
            })}
            revision={{
              queryKey: integrationKeys.connectorInstance(instance),
              read: async () => (await readConnectorInstance(instance)).etag,
            }}
            onConfirm={onDelete}
          />
        )}
      </div>
      <div className="mt-3 grid grid-cols-2 gap-2 text-xs">
        {instance.connector === "sql" ? (
          <SQLFacts instance={instance} t={t} />
        ) : instance.connector === "gravitee" ? (
          <>
            <GraviteeInstanceFacts instance={instance} t={t} />
            <Fact
              label={t("connectors.updatedAt")}
              value={updated(instance, t)}
            />
          </>
        ) : instance.connector === "vault" ? (
          <VaultFacts instance={instance} t={t} />
        ) : instance.connector === "cloudflare" ? (
          <CloudflareFacts instance={instance} t={t} />
        ) : instance.connector === "evidence" ? (
          <EvidenceFacts instance={instance} t={t} />
        ) : instance.connector === "keycloak" ? (
          <KeycloakFacts instance={instance} t={t} />
        ) : instance.connector === "elasticsearch" ? (
          <>
            <Fact
              label={t("connectors.esIndex")}
              value={instance.elasticsearch?.index ?? ""}
            />
            <Fact
              label={t("connectors.token")}
              value={
                instance.hasToken
                  ? t("connectors.tokenStored")
                  : t("connectors.tokenMissing")
              }
            />
            <Fact
              label={t("connectors.updatedAt")}
              value={updated(instance, t)}
            />
          </>
        ) : (
          <Fact
            label={t("connectors.updatedAt")}
            value={updated(instance, t)}
          />
        )}
      </div>
    </article>
  );
}

function EvidenceFacts({
  instance,
  t,
}: {
  instance: ConnectorInstance;
  t: TFunction;
}) {
  return (
    <>
      <Fact
        label={t("connectors.evidenceSource")}
        value={instance.evidence?.baseUrl ?? "-"}
        mono
      />
      <Fact
        label={t("connectors.evidenceQueries")}
        value={String(instance.evidence?.queries ?? 0)}
      />
      <Fact label={t("connectors.token")} value={tokenState(instance, t)} />
      <Fact label={t("connectors.updatedAt")} value={updated(instance, t)} />
    </>
  );
}

function KeycloakFacts({
  instance,
  t,
}: {
  instance: ConnectorInstance;
  t: TFunction;
}) {
  return (
    <>
      <Fact label={t("connectors.keycloakRealm")} value={instance.keycloak?.realm ?? ""} mono />
      <Fact
        label={t("connectors.keycloakManaged")}
        value={String(instance.keycloak?.managedClients?.length ?? 0)}
      />
      <Fact label={t("connectors.token")} value={tokenState(instance, t)} />
      <Fact label={t("connectors.updatedAt")} value={updated(instance, t)} />
    </>
  );
}

function CloudflareFacts({
  instance,
  t,
}: {
  instance: ConnectorInstance;
  t: TFunction;
}) {
  return (
    <>
      <Fact
        label={t("connectors.cloudflareListId")}
        value={instance.cloudflare?.listId ?? ""}
      />
      <Fact
        label={t("connectors.protectedRanges")}
        value={String(instance.cloudflare?.protectedRanges?.length ?? 0)}
      />
      <Fact
        label={t("connectors.cloudflareLists")}
        value={String(instance.cloudflare?.lists?.length ?? 0)}
      />
      <Fact
        label={t("connectors.token")}
        value={
          instance.hasToken
            ? t("connectors.tokenStored")
            : t("connectors.tokenMissing")
        }
      />
      <Fact label={t("connectors.updatedAt")} value={updated(instance, t)} />
    </>
  );
}

function VaultFacts({
  instance,
  t,
}: {
  instance: ConnectorInstance;
  t: TFunction;
}) {
  return (
    <>
      <Fact label={t("connectors.token")} value={tokenState(instance, t)} />
      <Fact label={t("connectors.updatedAt")} value={updated(instance, t)} />
      <Fact
        label={t("connectors.vaultMount")}
        value={instance.vault?.mount ?? "-"}
        mono
      />
      <Fact
        label={t("connectors.allowedPathPrefixes")}
        value={(instance.vault?.allowedPathPrefixes ?? []).join(", ") || "-"}
        mono
      />
    </>
  );
}

function SQLFacts({
  instance,
  t,
}: {
  instance: ConnectorInstance;
  t: TFunction;
}) {
  const sql = instance.sql;
  const source = sql?.credentialSource;
  return (
    <>
      <Fact label={t("connectors.sqlDriver")} value={sql?.driver ?? "-"} mono />
      <Fact label={t("connectors.updatedAt")} value={updated(instance, t)} />
      <Fact
        label={t("connectors.sqlTarget")}
        value={sql ? `${sql.host}:${sql.port}/${sql.database}` : "-"}
        mono
      />
      <Fact
        label={t("connectors.sqlCredentialSource")}
        value={source ? `${source.vaultInstance}/${source.role}` : "-"}
        mono
      />
      <Fact
        label={t("connectors.sqlTemplates")}
        value={String(sql?.templates.length ?? 0)}
      />
    </>
  );
}

function Fact({
  label,
  value,
  mono,
}: {
  label: string;
  value: string;
  mono?: boolean;
}) {
  return (
    <div className="min-w-0">
      <p className="text-2xs uppercase text-muted-foreground">{label}</p>
      <p className={cn("truncate", mono && "font-mono")}>{value}</p>
    </div>
  );
}

function tokenState(instance: ConnectorInstance, t: TFunction) {
  return instance.hasToken
    ? t("connectors.tokenStored")
    : t("connectors.tokenMissing");
}

function updated(instance: ConnectorInstance, t: TFunction) {
  return instance.updatedAt
    ? formatRelative(instance.updatedAt)
    : t("connectors.never");
}
