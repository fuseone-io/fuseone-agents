import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { FieldValues, Path, UseFormReturn } from "react-hook-form";
import { ChevronDown } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from "@/components/ui/form";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { TOKEN_AUTH_METHODS } from "@/features/integrations/mcp/sign-in-config";

type TextField = "clientID" | "clientSecret" | "scopes" | "authorizeURL" | "tokenURL" | "resource";

type Field = TextField | "tokenAuthMethod";

/**
 * The inputs of a server's browser sign-in: the client, then what is rarely
 * needed under Advanced. The same inputs on the server's page, where they are
 * a form of their own, and in the server sheet, where they sit under `prefix`
 * inside the sheet's form.
 */
export function SignInConfigFields<T extends FieldValues>({
  form,
  prefix = "",
}: {
  form: UseFormReturn<T>;
  prefix?: string;
}) {
  const { t } = useTranslation();
  const at = (field: Field) => `${prefix}${field}` as Path<T>;
  const advancedFilled = (["authorizeURL", "tokenURL", "resource"] as const).some(
    (field) => form.getValues(at(field)) !== "",
  );
  const [advanced, setAdvanced] = useState(advancedFilled);
  return (
    <div className="space-y-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <SignInInput form={form} name={at("clientID")} label={t("mcp.signIn.clientID")} />
        <SignInInput form={form} name={at("clientSecret")} label={t("mcp.signIn.clientSecret")} secret />
      </div>
      <SignInInput form={form} name={at("scopes")} label={t("mcp.signIn.scopes")} />
      <Collapsible open={advanced} onOpenChange={setAdvanced}>
        <CollapsibleTrigger asChild>
          <Button type="button" variant="ghost" size="sm" className="-ml-2">
            <ChevronDown className="size-3.5" />
            {t("mcp.signIn.advanced")}
          </Button>
        </CollapsibleTrigger>
        <CollapsibleContent className="grid gap-3 pt-2 sm:grid-cols-2">
          <SignInInput form={form} name={at("authorizeURL")} label={t("mcp.signIn.authorizeURL")} />
          <SignInInput form={form} name={at("tokenURL")} label={t("mcp.signIn.tokenURL")} />
          <SignInInput form={form} name={at("resource")} label={t("mcp.signIn.resource")} />
          <FormField
            control={form.control}
            name={at("tokenAuthMethod")}
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t("mcp.signIn.tokenAuthMethod")}</FormLabel>
                <Select value={field.value} onValueChange={field.onChange}>
                  <FormControl>
                    <SelectTrigger className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                  </FormControl>
                  <SelectContent>
                    {TOKEN_AUTH_METHODS.map((method) => (
                      <SelectItem key={method} value={method}>
                        {t(`mcp.signIn.method.${method}`)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </FormItem>
            )}
          />
        </CollapsibleContent>
      </Collapsible>
    </div>
  );
}

function SignInInput<T extends FieldValues>({
  form,
  name,
  label,
  secret = false,
}: {
  form: UseFormReturn<T>;
  name: Path<T>;
  label: string;
  secret?: boolean;
}) {
  return (
    <FormField
      control={form.control}
      name={name}
      render={({ field }) => (
        <FormItem>
          <FormLabel>{label}</FormLabel>
          <FormControl>
            <Input {...field} type={secret ? "password" : "text"} autoComplete="off" className="font-mono" />
          </FormControl>
          <FormMessage />
        </FormItem>
      )}
    />
  );
}
