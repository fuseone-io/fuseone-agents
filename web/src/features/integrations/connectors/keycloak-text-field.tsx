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
import type { KeycloakInstanceValues } from "@/features/integrations/connectors/keycloak-instance-model";

type FieldName =
  | "baseUrl"
  | "realm"
  | "clientId"
  | "token"
  | `managed.${number}.clientId`
  | `managed.${number}.id`;

/** One labelled machine value of the Keycloak form: an address, a name, an id. */
export function KeycloakTextField({
  name,
  label,
  description,
  secret = false,
}: {
  name: FieldName;
  label: string;
  description?: string;
  secret?: boolean;
}) {
  const { control } = useFormContext<KeycloakInstanceValues>();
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
              type={secret ? "password" : "text"}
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
