import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { askerName } from "@/features/channels/asker-names";
import { problemMessage } from "@/lib/api/problem-message";

type Person = { id: string; display: string };

/**
 * The people on a conversation's list, as far as the picker can name them.
 *
 * Only once the eligible people are read: while they load, or when they could
 * not be read, an empty list here would read as "anybody may ask", which is the
 * one thing the screen must never claim on a guess.
 */
export function ConversationAskersList({
  people,
  askers,
  unread,
  onRemove,
}: {
  people: { data?: { items: Person[] }; isError: boolean; isFetching: boolean; error: unknown; refetch: () => unknown };
  askers: string[];
  unread: boolean;
  onRemove: (id: string) => void;
}) {
  const { t } = useTranslation();
  if (unread) return <p className="text-xs text-warning">{t("channels.askersUnread")}</p>;
  if (people.isError) return <ListUnread error={people.error} fetching={people.isFetching} retry={people.refetch} />;
  if (!people.data || people.isFetching) return <Skeleton className="h-5 w-48" />;
  if (askers.length === 0) {
    return <p className="text-xs text-muted-foreground">{t("channels.askersAnybody")}</p>;
  }
  const offered = people.data.items;
  return (
    <div className="flex flex-wrap gap-1">
      {askers.map((id) => {
        const person = offered.find((one) => one.id === id);
        // The identifier where the picker cannot name somebody: showing nothing
        // would make the list look shorter than it is.
        const name = askerName(offered, id);
        return (
          <Badge key={id} variant="outline" className="gap-1">
            {name}
            {!person && <span className="text-muted-foreground">{t("channels.askersNotOffered")}</span>}
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="size-4"
              aria-label={t("channels.askersRemove", { person: name })}
              onClick={() => onRemove(id)}
            >
              ×
            </Button>
          </Badge>
        );
      })}
    </div>
  );
}

function ListUnread({ error, fetching, retry }: { error: unknown; fetching: boolean; retry: () => unknown }) {
  const { t } = useTranslation();
  return (
    <div className="grid gap-1">
      <p className="text-xs text-warning">{problemMessage(error, t)}</p>
      <Button type="button" variant="outline" size="sm" className="w-fit" disabled={fetching} onClick={() => void retry()}>
        {t("common.retry")}
      </Button>
    </div>
  );
}
