import { useFormContext } from "react-hook-form";
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from "@/components/ui/form";
import { Input } from "@/components/ui/input";
import type { CloudflareInstanceValues } from "@/features/integrations/connectors/cloudflare-instance-model";

type FieldName =
  | "accountId"
  | "listId"
  | "baseUrl"
  | "token"
  | "maxBlocksPerDay"
  | "maxEntries";

/** One labelled machine value of the Cloudflare form: an id, a URL, a count. */
export function CloudflareTextField({
  name,
  label,
  description,
  type = "text",
}: {
  name: FieldName;
  label: string;
  description?: string;
  type?: "text" | "password" | "number";
}) {
  const { control } = useFormContext<CloudflareInstanceValues>();
  return (
    <FormField
      control={control}
      name={name}
      render={({ field }) => (
        <FormItem>
          <FormLabel>{label}</FormLabel>
          <FormControl>
            <Input
              {...field}
              // An empty count is zero, the default; showing 0 would read as a
              // limit of nothing.
              value={type === "number" && field.value === 0 ? "" : field.value}
              type={type}
              min={type === "number" ? 0 : undefined}
              autoComplete="off"
              className="font-mono"
            />
          </FormControl>
          {description && <FormDescription>{description}</FormDescription>}
          <FormMessage />
        </FormItem>
      )}
    />
  );
}
