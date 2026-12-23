import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { z } from "zod";

import { api, isApiError, unwrap } from "@/api/client";
import { AuthLayout } from "@/components/auth-layout";
import { FormField } from "@/components/form-field";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { nextStepFor } from "@/lib/auth";
import { emailSchema, setServerErrors } from "@/lib/forms";
import { attemptsRemainingOf } from "@/lib/mfa";
import { sessionQuery, type Session } from "@/lib/session";

type Search = { redirect?: string; step?: "code" };

export const Route = createFileRoute("/login")({
  validateSearch: (search: Record<string, unknown>): Search => ({
    redirect: typeof search.redirect === "string" ? search.redirect : undefined,
    step: search.step === "code" ? "code" : undefined,
  }),
  component: LoginPage,
});

/**
 * Sign in is two steps on one screen (add-mfa design D7): email and password, then a code from
 * the authenticator app (or a recovery code). A user without MFA goes to /mfa/setup instead.
 */
function LoginPage() {
  const { redirect, step } = Route.useSearch();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  // Shown on the password step after the code step gave up (too many codes, or timed out).
  const [restartReason, setRestartReason] = useState<string>();

  const restart = (reason: string) => {
    // The pending session is gone (revoked, expired or signed out): drop it from the cache, or
    // the app's route guards would keep sending the user back to the code step.
    queryClient.clear();
    setRestartReason(reason);
    void navigate({ to: "/login", search: { redirect }, replace: true });
  };

  return step === "code" ? (
    <CodeStep redirect={redirect} onRestart={restart} />
  ) : (
    <PasswordStep redirect={redirect} notice={restartReason} />
  );
}

/** Puts a fresh session in the cache, dropping anything cached under a previous one. */
function useStartSession() {
  const queryClient = useQueryClient();
  return (session: Session) => {
    queryClient.clear();
    queryClient.setQueryData(sessionQuery.queryKey, session);
  };
}

const passwordSchema = z.object({
  email: emailSchema,
  password: z.string().min(1, "Enter your password"),
});
type PasswordValues = z.infer<typeof passwordSchema>;

function PasswordStep({ redirect, notice }: { redirect?: string; notice?: string }) {
  const navigate = useNavigate();
  const startSession = useStartSession();
  const form = useForm<PasswordValues>({
    resolver: zodResolver(passwordSchema),
    defaultValues: { email: "", password: "" },
  });
  const { errors } = form.formState;

  const signIn = useMutation({
    mutationFn: (values: PasswordValues) => unwrap(api.POST("/auth/login", { body: values })),
    onSuccess: async (session) => {
      startSession(session);
      // verification_required → the code step; setup_required → /mfa/setup.
      await navigate({ ...nextStepFor(session.mfa_status, redirect), replace: true });
    },
    onError: (err) => {
      form.resetField("password");
      setServerErrors(err, form.setError, ["email", "password"]);
    },
  });

  return (
    <AuthLayout title="Sign in" description="Use the email address your practice invited.">
      <form className="grid gap-4" noValidate onSubmit={form.handleSubmit((v) => signIn.mutate(v))}>
        {notice && !errors.root?.server && (
          <Alert variant="destructive">
            <AlertDescription>{notice}</AlertDescription>
          </Alert>
        )}
        {errors.root?.server && (
          <Alert variant="destructive">
            <AlertDescription>{errors.root.server.message}</AlertDescription>
          </Alert>
        )}
        <FormField
          label="Email"
          type="email"
          autoComplete="username"
          autoFocus
          error={errors.email?.message}
          {...form.register("email")}
        />
        <FormField
          label="Password"
          type="password"
          autoComplete="current-password"
          error={errors.password?.message}
          {...form.register("password")}
        />
        <Button type="submit" disabled={signIn.isPending}>
          {signIn.isPending ? "Signing in…" : "Sign in"}
        </Button>
        <Link to="/forgot-password" className="text-center text-sm text-muted-foreground underline-offset-4 hover:underline">
          Forgot your password?
        </Link>
      </form>
    </AuthLayout>
  );
}

const codeSchema = z.object({ code: z.string().trim().min(1, "Enter the code") });

function CodeStep({ redirect, onRestart }: { redirect?: string; onRestart: (reason: string) => void }) {
  const navigate = useNavigate();
  const startSession = useStartSession();
  const [useRecovery, setUseRecovery] = useState(false);
  const form = useForm<z.infer<typeof codeSchema>>({
    resolver: zodResolver(codeSchema),
    defaultValues: { code: "" },
  });
  const { errors } = form.formState;

  const verify = useMutation({
    mutationFn: (code: string) => unwrap(api.POST("/auth/mfa/verify", { body: { code } })),
    onSuccess: async (session) => {
      startSession(session);
      await navigate({ ...nextStepFor(session.mfa_status, redirect), replace: true });
    },
    onError: (err) => {
      form.resetField("code");
      const remaining = attemptsRemainingOf(err);
      if (remaining === 0) {
        onRestart("Too many incorrect codes. Sign in again.");
      } else if (remaining !== undefined) {
        const tries = remaining === 1 ? "1 attempt" : `${remaining} attempts`;
        form.setError("code", { message: `That code isn't right. ${tries} left.` });
      } else if (isApiError(err, 401)) {
        onRestart("Your sign-in timed out. Sign in again.");
      } else {
        setServerErrors(err, form.setError, ["code"]);
      }
    },
  });

  const startAgain = async () => {
    // Drop the pending session; ignore failures (it may have expired already).
    await api.POST("/auth/logout").catch(() => undefined);
    onRestart("");
  };

  return (
    <AuthLayout
      title="Enter your code"
      description={
        useRecovery
          ? "Enter one of the recovery codes you saved when you set up your authenticator app."
          : "Open your authenticator app and enter the 6-digit code for Dental SaaS."
      }
    >
      <form className="grid gap-4" noValidate onSubmit={form.handleSubmit(({ code }) => verify.mutate(code))}>
        {errors.root?.server && (
          <Alert variant="destructive">
            <AlertDescription>{errors.root.server.message}</AlertDescription>
          </Alert>
        )}
        <FormField
          key={useRecovery ? "recovery" : "totp"}
          label={useRecovery ? "Recovery code" : "Authenticator code"}
          autoComplete="one-time-code"
          inputMode={useRecovery ? "text" : "numeric"}
          placeholder={useRecovery ? "xxxxx-xxxxx" : "123456"}
          autoFocus
          error={errors.code?.message}
          {...form.register("code")}
        />
        <Button type="submit" disabled={verify.isPending}>
          {verify.isPending ? "Checking…" : "Verify"}
        </Button>
        <div className="flex justify-between text-sm text-muted-foreground">
          <button
            type="button"
            className="underline-offset-4 hover:underline"
            onClick={() => {
              setUseRecovery((v) => !v);
              form.clearErrors();
            }}
          >
            {useRecovery ? "Use your authenticator app" : "Use a recovery code"}
          </button>
          <button type="button" className="underline-offset-4 hover:underline" onClick={startAgain}>
            Start again
          </button>
        </div>
      </form>
    </AuthLayout>
  );
}
