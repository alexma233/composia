<script lang="ts">
  import type { PageData } from "./$types";
  import ServiceWorkspaceContent from "./service-workspace-content.svelte";

  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();
</script>

{#key data.folder}
  <ServiceWorkspaceContent {data} folder={data.folder} />
{/key}
