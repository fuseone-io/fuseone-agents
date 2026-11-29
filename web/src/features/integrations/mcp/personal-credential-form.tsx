import { useTranslation } from "react-i18next";
import { ChevronDown } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import type { MCPUserCredential } from "@/features/integrations/api";
import type { CredentialServer } from "@/features/integrations/mcp/credential-server";
import type { ServerRecipe } from "@/features/integrations/mcp/api";
import { BrowserSignIn, type SignInState } from "@/features/integrations/mcp/browser-sign-in";
import { RefusedGrantNotice } from "@/features/integrations/mcp/refused-grant-notice";
import { PersonalCredentialFields } from "@/features/integrations/mcp/personal-credential-fields";
import { usePersonalCredentialWrite } from "@/features/integrations/mcp/use-personal-credential-write";

/**
 * The signed-in person's own credential for one server.
 *
 * A server people sign in to leads with the sign-in, which says whether the
 * person is connected and reconnects or disconnects them. Typing a credential
 * in stays possible there, folded away: it is the rare way in, and the one a
 * person reading "OAuth" took for the sign-in.
 */
export function PersonalCredentialForm({
  server,
  recipe,
  credential,
}: {
  server: CredentialServer;
  recipe: ServerRecipe | null;
  credential: MCPUserCredential | null;
}) {
  const { t } = useTranslation();
  const write = usePersonalCredentialWrite(server.name);
  const fields = <PersonalCredentialFields recipe={recipe} credential={credential} write={write} />;
  if (!server.signIn) {
    if (!credential?.needsReconnect) return fields;
    return (
      <>
        <RefusedGrantNotice onRemove={() => void write.revoke()} pending={write.pending} />
        {fields}
      </>
    );
  }
  return (
    <>
      <BrowserSignIn
        server={server.name}
        state={signInState(credential)}
        onDisconnect={() => void write.revoke()}
        pending={write.pending}
      />
      <Collapsible>
        <CollapsibleTrigger asChild>
          <Button type="button" variant="ghost" size="sm" className="-ml-2">
            <ChevronDown className="size-3.5" />
            {t("mcp.signIn.pasteManually")}
          </Button>
        </CollapsibleTrigger>
        <CollapsibleContent className="space-y-3 pt-2">{fields}</CollapsibleContent>
      </Collapsible>
    </>
  );
}

function signInState(credential: MCPUserCredential | null): SignInState {
  if (credential?.needsReconnect) return "expired";
  return credential?.hasCredential ? "connected" : "none";
}
