<script lang="ts">
  import { goto } from "$app/navigation";
  import type { PageData } from "./$types";

  import { getMessages } from "$lib/i18n";
  import { signIn } from "$lib/api/session";

  import { Alert, AlertTitle } from "$lib/components/ui/alert";
  import { Button } from "$lib/components/ui/button";
  import {
    Card,
    CardContent,
    CardHeader,
    CardTitle,
  } from "$lib/components/ui/card";
  import { Input } from "$lib/components/ui/input";
  import { Label } from "$lib/components/ui/label";
  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();
  const messages = getMessages();
  let key = $state("");
  let failure = $state<"invalidCredentials" | "signInForbidden" | "signInUnavailable" | "navigationFailed" | null>(null);
  let pending = $state(false);
  const secureConnection = window.isSecureContext;

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (pending || !secureConnection) return;
    pending = true;
    failure = null;
    try {
      const response = await signIn(key.trim()).catch(() => null);
      if (!response?.ok) {
        failure = response?.status === 401
          ? "invalidCredentials"
          : response?.status === 403 ? "signInForbidden" : "signInUnavailable";
        return;
      }
      key = "";
      await goto(data.next, { invalidateAll: true, replaceState: true });
    } catch {
      failure = "navigationFailed";
    } finally {
      pending = false;
    }
  }
</script>

<svelte:head>
  <title>{$messages.auth.login.pageTitle}</title>
</svelte:head>

<main class="flex min-h-screen items-center justify-center px-4 py-10">
  <Card class="w-full max-w-md border-border/70 bg-background/95 shadow-lg backdrop-blur">
    <CardHeader class="space-y-2 text-center">
      <CardTitle class="text-2xl font-semibold tracking-tight" level="1">
        {$messages.auth.login.title}
      </CardTitle>
    </CardHeader>
    <CardContent>
      <form onsubmit={submit} class="space-y-4">
        <div class="space-y-2">
          <Label for="key">{$messages.auth.login.apiKey}</Label>
          <Input
            id="key"
            name="key"
            type="password"
            autocomplete="off"
            bind:value={key}
            disabled={!secureConnection}
            required
          />
        </div>

        {#if !secureConnection || failure}
          <Alert variant="destructive">
            <AlertTitle>
              {!secureConnection
                ? $messages.auth.login.secureConnectionRequired
                : failure && $messages.auth.login[failure]}
            </AlertTitle>
          </Alert>
        {/if}

        <Button type="submit" disabled={pending || !secureConnection} class="w-full">
          {$messages.auth.login.submit}
        </Button>
      </form>
    </CardContent>
  </Card>
</main>
