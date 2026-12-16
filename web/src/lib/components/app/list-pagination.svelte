<script lang="ts">
  import {
    Pagination,
    PaginationContent,
    PaginationEllipsis,
    PaginationItem,
    PaginationLink,
    PaginationNextButton,
    PaginationPrevButton,
  } from "$lib/components/ui/pagination";

  interface Props {
    count: number;
    perPage: number;
    page: number;
    onPageChange?: (page: number) => void;
    disablePrev?: boolean;
    disableNext?: boolean;
  }

  let {
    count,
    perPage,
    page = $bindable(),
    onPageChange,
    disablePrev,
    disableNext,
  }: Props = $props();
</script>

<Pagination {count} {perPage} bind:page {onPageChange}>
  {#snippet children({ pages, currentPage })}
    <PaginationContent>
      <PaginationItem>
        <PaginationPrevButton disabled={disablePrev} />
      </PaginationItem>

      {#each pages as page (page.key)}
        {#if page.type === "ellipsis"}
          <PaginationItem>
            <PaginationEllipsis />
          </PaginationItem>
        {:else}
          <PaginationItem>
            <PaginationLink {page} isActive={currentPage === page.value} />
          </PaginationItem>
        {/if}
      {/each}

      <PaginationItem>
        <PaginationNextButton disabled={disableNext} />
      </PaginationItem>
    </PaginationContent>
  {/snippet}
</Pagination>
