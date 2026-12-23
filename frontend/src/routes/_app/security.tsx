import { useMutation } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { RefreshCw } from "lucide-react";

import { api, unwrap } from "@/api/client";
import { RecoveryCodes } from "@/components/mfa/recovery-codes";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useSession } from "@/lib/session";

/** The signed-in user's own security settings (not organisation settings). */
export const Route = createFileRoute("/_app/security")({
  component: SecurityPage,
});

function SecurityPage() {
  const session = useSession();
  const regenerate = useMutation({
    mutationFn: () => unwrap(api.POST("/auth/mfa/recovery-codes")),
  });

  return (
    <div className="grid max-w-2xl gap-4">
      <h1 className="text-xl font-semibold tracking-tight">Security</h1>
      <Card>
        <CardHeader>
          <CardTitle>
            <h2>Recovery codes</h2>
          </CardTitle>
          <CardDescription>
            Recovery codes let you sign in if you lose access to your authenticator app. Each one works once. Generating new
            codes replaces all of your old ones.
          </CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4">
          {regenerate.isError && (
            <Alert variant="destructive">
              <AlertDescription>{regenerate.error.message}</AlertDescription>
            </Alert>
          )}
          {regenerate.data ? (
            <>
              <Alert>
                <AlertDescription>
                  Your old recovery codes no longer work. Save these new codes now: this is the only time they're shown.
                </AlertDescription>
              </Alert>
              <RecoveryCodes codes={regenerate.data.recovery_codes} email={session.user.email} />
            </>
          ) : (
            <div>
              <Button variant="outline" onClick={() => regenerate.mutate()} disabled={regenerate.isPending}>
                <RefreshCw aria-hidden />
                {regenerate.isPending ? "Generating…" : "Generate new recovery codes"}
              </Button>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
