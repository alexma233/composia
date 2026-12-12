import { loadNodes, loadServices } from "$lib/api/controller";

export async function loadListFilterOptions() {
  const [services, nodes] = await Promise.all([
    loadServices(1, 200).catch(() => null),
    loadNodes().catch(() => null),
  ]);
  return {
    services: services?.items ?? [],
    nodes: nodes ?? [],
    unavailable: services === null || nodes === null,
  };
}
