import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, createFileRoute, redirect as redirectTo, useNavigate } from "@tanstack/react-router";
import QRCode from "qrcode";
import { useEffect, useState } from "react";
import { useForm } from "react-hook-form";
import { z } from "zod";

import { api, isApiError, unwrap, type Schemas } from "@/api/client";
import { AuthLayout } from "@/components/auth-layout";
import { FormField } from "@/components/form-field";
import { RecoveryCodes } from "@/components/mfa/recovery-codes";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { nextStepFor, safeRedirect } from "@/lib/auth";
import { setServerErrors } from "@/lib/forms";
import { sessionQuery, type Session } from "@/lib/session";

/**
 * MFA setup for a pending session with mfa_status "setup_required" (add-mfa design D7): scan a
 * QR code, confirm a code, then save the recovery codes, which are shown only this once.
 */
export const Route = createFileRoute("/mfa/setup")({
  validateSearch: (search: Record<string, unknown>): { redirect?: string } => ({
    redirect: typeof search.redirect === "string" ? search.redirect : undefined,
  }),
  beforeLoad: async ({ context, search }) => {
    let session: Session;
    try {
      session = await context.queryClient.fetchQuery({ ...sessionQuery, staleTime: 0 });
    } catch (err) {
      if (isApiError(err, 401)) throw redirectTo({ to: "/login", search: { redirect: search.redirect }, replace: true });
      throw err;
    }
    // Only a session that still needs setup belongs here.
    if (session.mfa_status !== "setup_required") {
      throw redirectTo({ ...nextStepFor(session.mfa_status, search.redirect), replace: true });
    }
  },
  component: MfaSetupPage,
});

type Done = Schemas["MfaSetupComplete"];

function MfaSetupPage() {
  const { redirect } = Route.useSearch();
  const [done, setDone] = useState<Done>();
  return done ? <SaveCodes done={done} redirect={redirect} /> : <ScanAndConfirm onDone={setDone} />;
}

const codeSchema = z.object({
  code: z
    .string()
    // Apps often show the code as "123 456".
    .transform((s) => s.replace(/\s/g, ""))
    .pipe(z.string().regex(/^\d{6}$/, "Enter the 6-digit code from your app")),
});

function ScanAndConfirm({ onDone }: { onDone: (d: Done) => void }) {
  // A POST, but run as a query so a re-render (or StrictMode) doesn't start setup twice.
  // Disabled once done, so clearing the cache afterwards doesn't start it again.
  const setup = useQuery({
    queryKey: ["mfa-setup"],
    queryFn: () => unwrap(api.POST("/auth/mfa/setup")),
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  });
  const form = useForm<z.infer<typeof codeSchema>>({ resolver: zodResolver(codeSchema), defaultValues: { code: "" } });
  const { errors } = form.formState;

  const confirm = useMutation({
    mutationFn: (code: string) => unwrap(api.POST("/auth/mfa/setup/confirm", { body: { code } })),
    onSuccess: onDone,
    onError: (err) => {
      form.resetField("code");
      setServerErrors(err, form.setError, ["code"]);
    },
  });

  if (setup.isPending) {
    return <AuthLayout title="Set up your authenticator app">Preparing…</AuthLayout>;
  }
  if (setup.isError) {
    const timedOut = isApiError(setup.error, 401);
    return (
      <AuthLayout title={timedOut ? "Sign-in timed out" : "Something went wrong"}>
        <div className="grid gap-4 text-sm">
          <p>{timedOut ? "Sign in again to set up your authenticator app." : "We couldn't start setup. Try again in a moment."}</p>
          <Link to="/login" className="underline underline-offset-4">
            Go to sign in
          </Link>
        </div>
      </AuthLayout>
    );
  }

  const { secret, otpauth_uri } = setup.data;
  return (
    <AuthLayout
      title="Set up your authenticator app"
      description="Your practice requires a code from an authenticator app (such as Google Authenticator, Microsoft Authenticator or 1Password) each time you sign in."
    >
      <form className="grid gap-4" noValidate onSubmit={form.handleSubmit(({ code }) => confirm.mutate(code))}>
        <ol className="grid list-decimal gap-3 pl-5 text-sm">
          <li>
            Scan this QR code with your app.
            <QrCode value={otpauth_uri} />
            <details className="text-muted-foreground">
              <summary className="cursor-pointer">Can't scan it? Enter this key instead</summary>
              <code aria-label="Setup key" className="mt-1 block break-all font-mono text-foreground">
                {secret.match(/.{1,4}/g)?.join(" ")}
              </code>
            </details>
          </li>
          <li>Enter the 6-digit code the app shows.</li>
        </ol>
        {errors.root?.server && (
          <Alert variant="destructive">
            <AlertDescription>{errors.root.server.message}</AlertDescription>
          </Alert>
        )}
        <FormField
          label="Code from your app"
          autoComplete="one-time-code"
          inputMode="numeric"
          placeholder="123456"
          error={errors.code?.message}
          {...form.register("code")}
        />
        <Button type="submit" disabled={confirm.isPending}>
          {confirm.isPending ? "Checking…" : "Confirm"}
        </Button>
      </form>
    </AuthLayout>
  );
}

/**
 * Renders the otpauth:// URI as a QR code, in the browser: the secret is never sent to a
 * third-party QR service.
 */
function QrCode({ value }: { value: string }) {
  const [svg, setSvg] = useState<string>();
  useEffect(() => {
    let live = true;
    void QRCode.toString(value, { type: "svg", margin: 1, errorCorrectionLevel: "M" }).then((s) => live && setSvg(s));
    return () => {
      live = false;
    };
  }, [value]);
  if (!svg) return <div className="my-3 size-44 rounded-md bg-muted" aria-hidden />;
  return (
    <img
      className="my-3 size-44 rounded-md border bg-white p-1"
      alt="QR code to scan with your authenticator app"
      src={`data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`}
    />
  );
}

function SaveCodes({ done, redirect }: { done: Done; redirect?: string }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  const continueToApp = async () => {
    // eslint-disable-next-line @typescript-eslint/no-unused-vars
    const { recovery_codes, ...session } = done;
    queryClient.clear();
    queryClient.setQueryData(sessionQuery.queryKey, session as Session);
    await navigate({ to: safeRedirect(redirect), replace: true });
  };

  return (
    <AuthLayout
      title="Save your recovery codes"
      description="If you lose your phone, each of these codes lets you sign in once. This is the only time they're shown."
    >
      <div className="grid gap-4">
        <RecoveryCodes codes={done.recovery_codes} email={done.user.email} />
        <Button onClick={continueToApp}>I've saved my codes, continue</Button>
      </div>
    </AuthLayout>
  );
}
