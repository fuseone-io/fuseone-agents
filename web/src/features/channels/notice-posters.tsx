import { useTranslation } from "react-i18next";
import { Skeleton } from "@/components/ui/skeleton";

/** Who may post in a notice room, said in words, with each state a list has. */
export function NoticePosters({
  names,
  lacking,
  loading,
  failed,
}: {
  names: string[];
  /** A bound agent that is not granted the tool: nobody will post. */
  lacking: boolean;
  loading: boolean;
  failed: boolean;
}) {
  const { t } = useTranslation();
  if (loading) return <Skeleton className="h-4 w-48" />;
  const said = failed
    ? t("channels.noticePostersFailed")
    : lacking
      ? t("channels.noticeBoundLacksTool")
      : names.length === 0
      ? t("channels.noNoticePosters")
      : t("channels.noticePosters", { names: names.join(", ") });
  return <p className="text-sm text-muted-foreground">{said}</p>;
}
