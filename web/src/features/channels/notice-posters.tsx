import { useTranslation } from "react-i18next";
import { Skeleton } from "@/components/ui/skeleton";

/** Who may post in a notice room, said in words, with each state a list has. */
export function NoticePosters({
  names,
  loading,
  failed,
}: {
  names: string[];
  loading: boolean;
  failed: boolean;
}) {
  const { t } = useTranslation();
  if (loading) return <Skeleton className="h-4 w-48" />;
  const said = failed
    ? t("channels.noticePostersFailed")
    : names.length === 0
      ? t("channels.noNoticePosters")
      : t("channels.noticePosters", { names: names.join(", ") });
  return <p className="text-sm text-muted-foreground">{said}</p>;
}
