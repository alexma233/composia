import { page } from "$app/state";

export async function loadPageContent<T>(routeId: string, content: Promise<T>) {
  // A pending promise would replace the mounted form with its loading skeleton.
  return { content: page.route.id === routeId ? await content : content };
}
