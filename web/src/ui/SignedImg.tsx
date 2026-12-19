// Drop-in <img> that resolves hub `/api/v1/...` URLs to short-lived single-resource signed URLs.
// Non-hub URLs (data:, blob:, https:, static assets) render immediately on the first frame without touching hooks.
// While signing a hub URL, omitting `src` with empty `alt` sends no network request and preserves layout/attributes.
import { forwardRef, type ComponentPropsWithoutRef } from "react";
import { isHubApiURL, useSignedURL } from "../lib/url-sign-reads";

const SignedHubImg = forwardRef<HTMLImageElement, ComponentPropsWithoutRef<"img"> & { src: string }>(
  function SignedHubImg({ src, alt, ...rest }, ref) {
    const signed = useSignedURL(src);
    return <img ref={ref} src={signed} alt={signed ? alt : ""} {...rest} />;
  },
);

export const SignedImg = forwardRef<HTMLImageElement, ComponentPropsWithoutRef<"img">>(function SignedImg(
  { src, ...rest },
  ref,
) {
  if (!src || !isHubApiURL(src)) return <img ref={ref} src={src} {...rest} />;
  return <SignedHubImg ref={ref} src={src} {...rest} />;
});
