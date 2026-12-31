# Web integrations

- Isolate external sources and build adapters from application and API state. Keep presentation
  and page flow in application, and routing and static paths in Astro pages.
- `content/content.server.ts` owns collection reads. Preserve filtering, reference resolution
  and missing-index errors.
- The Node adapter shares a single Astro handler across both listeners. Apply the
  same Host, path and Cookie filtering before dev middleware and built static serving.
- GitHub adapters own validation, limits, cancellation, in-flight coalescing, cache keys,
  lifetimes and fallbacks. Read optional credentials only via `apps/web/src/config.server.ts`.
- `build/build-metadata.ts` owns compile-time environment and Git inputs. Preserve repository
  root discovery, version validation, fallback order and virtual constants.
- Check the matching GitHub adapter or build metadata tests under `apps/web/tests/`.
