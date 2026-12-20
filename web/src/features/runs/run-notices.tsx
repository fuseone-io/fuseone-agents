import { RefreshCw } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Mono } from "@/components/shared/mono";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { failureLabel } from "@/features/runtime/failure-labels";
import { useRunNotices } from "@/features/runs/run-notices-api";

const STATE_LABELS: Record<string, string> = {
  queued: "runs.noticeQueued",
  retrying: "runs.noticeRetrying",
  posted: "runs.noticePosted",
  stopped: "runs.noticeStopped",
};

/**
 * What became of each notice this run queued (NT-022): its room, where it
 * stands and, when it failed or was given up on, why. A refused call is in
 * the trail as its result; this is what happened after the queue took one.
 */
export function RunNotices({ runId }: { runId: string }) {
  const { t } = useTranslation();
  const notices = useRunNotices(runId);
  if (notices.isLoading) return <Skeleton className="h-10 w-full" />;
  if (notices.error) {
    return (
      <div className="grid gap-2 text-xs text-muted-foreground">
        <p>{t("runs.noticesFailed")}</p>
        <Button variant="outline" size="sm" className="justify-self-start" onClick={() => void notices.refetch()}>
          <RefreshCw aria-hidden className="size-4" />
          {t("common.retry")}
        </Button>
      </div>
    );
  }
  const items = notices.data?.items ?? [];
  if (items.length === 0) {
    return <p className="text-xs text-muted-foreground">{t("runs.noticesNone")}</p>;
  }
  return (
    <ul className="grid gap-2">
      {items.map((notice) => (
        <li key={`${notice.queuedAt}-${notice.destination}`} className="grid gap-1">
          <div className="flex items-center justify-between gap-2">
            <Mono>{notice.destination}</Mono>
            <Badge variant={notice.state === "stopped" ? "destructive" : "outline"}>
              {t(STATE_LABELS[notice.state] ?? notice.state)}
            </Badge>
          </div>
          {notice.code && <p className="text-xs text-muted-foreground">{t(failureLabel(notice.code))}</p>}
        </li>
      ))}
    </ul>
  );
}
