import { Megaphone } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import {
  useNoticeDestinations,
  type NoticeScope,
} from "@/features/agents/notice-destinations-api";

export const NOTICE_TOOL = "$fuseone.notify";

/**
 * Where the notice tool reaches, shown while it is granted (NT-022).
 *
 * The warning comes first because it is what granting means: this agent can
 * post in these rooms without asking anyone, even in Copilot. The list is the
 * one a run would be sealed with if it started now; an empty one says how a
 * room comes to take notices rather than leaving the author guessing.
 */
export function NoticeDestinationsNote({
  scope,
  granted,
}: {
  scope: NoticeScope;
  granted: string[];
}) {
  const { t } = useTranslation();
  const on = granted.includes(NOTICE_TOOL);
  const rooms = useNoticeDestinations(scope, on);
  if (!on) return null;

  return (
    <div className="grid gap-2 border-b border-border px-5 py-3 text-xs">
      <p className="flex items-center gap-2 font-medium">
        <Megaphone className="size-3.5" aria-hidden />
        {t("agents.noticeGranted")}
      </p>
      {rooms.isLoading ? (
        <Skeleton className="h-5 w-40" />
      ) : rooms.error ? (
        <p className="flex items-center gap-2 text-muted-foreground">
          {t("agents.noticeRoomsFailed")}
          <Button variant="outline" size="sm" className="h-6" onClick={() => void rooms.refetch()}>
            {t("common.retry")}
          </Button>
        </p>
      ) : (rooms.data?.destinations.length ?? 0) === 0 ? (
        <p className="text-muted-foreground">{t("agents.noticeNoRooms")}</p>
      ) : (
        <div className="flex flex-wrap gap-1">
          {rooms.data?.destinations.map((room) => (
            <Badge key={room.name} variant="outline">
              {room.name}
            </Badge>
          ))}
        </div>
      )}
    </div>
  );
}
