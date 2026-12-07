export const COMPANION_STORES = {
  chrome:
    "https://chromewebstore.google.com/detail/kjbongobknnnepbmahpllnaikijlmplb",
  firefox: "https://addons.mozilla.org/firefox/addon/b4companion/",
} as const;

export const companionStore = (userAgent: string): string | null => {
  if (userAgent.includes("Firefox/")) return COMPANION_STORES.firefox;
  if (userAgent.includes("Chrome/") && !/Android|Mobile/.test(userAgent))
    return COMPANION_STORES.chrome;
  return null;
};
