<script lang="ts">
  import type { PageData } from "./$types";
  import ContainerDetailContent from "./container-detail-content.svelte";

  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();
</script>

{#key JSON.stringify([data.nodeId, data.containerId])}
  <ContainerDetailContent {data} />
{/key}
