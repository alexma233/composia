<script lang="ts">
  import type { PageData } from "./$types";

  import ListPageSkeleton from "$lib/components/app/list-page-skeleton.svelte";
  import { getMessages } from "$lib/i18n";
  import ServicesContent from "./services-content.svelte";

  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();
  const messages = getMessages();
</script>

<svelte:head>
  <title>{$messages.services.title} - {$messages.app.name}</title>
  <meta name="description" content={$messages.services.pageDescription} />
</svelte:head>

{#await data.content}
  <ListPageSkeleton title={$messages.services.title} label={$messages.common.loadingWithDots} columns={5} />
{:then content}
  <ServicesContent data={content} repoHeadRead={data.repoHead} />
{/await}
