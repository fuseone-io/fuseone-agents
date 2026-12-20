import { useTranslation } from "react-i18next";

/**
 * What a step keeps open behind the run (NT-023): its reads stay available
 * for the rest of the run, its writes close once the run moves past it. Said
 * once, beside the steps, so an author does not repeat a lookup in every
 * later step to keep it within reach.
 */
export function StepsReachNote() {
  const { t } = useTranslation();
  return (
    <p className="text-2xs text-muted-foreground">{t("agents.stepsReachNote")}</p>
  );
}
