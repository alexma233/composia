import type { LayoutLoad } from "./$types";

import { loadDictionary } from "$lib/i18n";
import { normalizeLocale } from "$lib/i18n/locales";

export const ssr = false;

export const load: LayoutLoad = async () => {
  const locale = normalizeLocale(document.documentElement.lang);
  return { locale, dictionary: await loadDictionary(locale) };
};
