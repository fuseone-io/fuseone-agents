import { useTranslation } from "react-i18next";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useBindablePeople } from "@/features/channels/api";
import { personLabels } from "@/features/channels/person-labels";

/**
 * The person a link names, from the people who may be linked on this
 * connection. A list that could not be read says so: an empty picker would
 * read as nobody being linkable here.
 */
export function BindablePersonSelect({
  channel,
  value,
  onChange,
}: {
  channel: string;
  value: string;
  onChange: (principal: string) => void;
}) {
  const { t } = useTranslation();
  const { data, error } = useBindablePeople(channel);
  const people = data?.items ?? [];
  const labels = personLabels(people);

  if (error) {
    return (
      <p role="alert" className="text-xs text-danger">
        {t("channels.bindablePeopleUnavailable")}
      </p>
    );
  }
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger className="h-8 min-w-36 flex-1" aria-label={t("channels.person")}>
        <SelectValue placeholder={t("channels.pickPerson")} />
      </SelectTrigger>
      <SelectContent>
        {people.map((person) => (
          <SelectItem key={person.id} value={person.id}>
            {labels.get(person.id)}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
