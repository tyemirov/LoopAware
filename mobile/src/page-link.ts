import type { Site } from "./types";

const originSeparator = /[,;\s]+/;
const websiteOrigin = /^https?:\/\/[^/?#]+/i;

/** Returns the browser address of a recorded page path at the site's first website origin, or null when the site has none. */
export function sitePageURL(site: Site, path: string): string | null {
  for (const allowedOrigin of site.allowed_origin.split(originSeparator)) {
    const origin = websiteOrigin.exec(allowedOrigin)?.[0];
    if (origin) {
      // Recorded paths are decoded, so "?" and "#" belong to the path.
      return `${origin}${path.split("/").map(encodeURIComponent).join("/")}`;
    }
  }
  return null;
}
