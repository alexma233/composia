<script lang="ts">
  import { page } from "$app/state";
  import {
    Alert,
    AlertTitle,
    AlertDescription,
  } from "$lib/components/ui/alert";
  import { Button } from "$lib/components/ui/button";
  import { getMessages } from "$lib/i18n";

  const messages = getMessages();
</script>

<main class="page-shell">
  <Alert variant="destructive">
    <AlertTitle>{$messages.error.loadFailed}</AlertTitle>
    {#if page.status === 503}
      <AlertDescription>{$messages.error.sessionUnavailable}</AlertDescription>
      <Button
        type="button"
        size="sm"
        variant="outline"
        onclick={() => window.location.reload()}
      >
        {$messages.common.refresh}
      </Button>
    {/if}
  </Alert>
</main>
