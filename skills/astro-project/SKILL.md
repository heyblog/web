---
name: astro-project
description: Use when developing or changing Astro routes, pages, layouts, middleware, endpoints, SSR, prerendering, content, integrations, configuration, or Astro/Svelte rendering boundaries in this repository.
---

# Astro Project

Check the applicable Web instructions. For adapter, integration or rendering changes,
use `apps/web/package.json` and `apps/web/astro.config.ts` to identify the installed
version and deployment constraints. Verify unfamiliar or version-sensitive behavior
against that version and official Astro docs. Use the Astro Docs MCP if available
or consult `https://docs.astro.build` directly.

- Keep route files thin. Astro owns routing, rendering, middleware and island placement.
- Decide server rendering, prerendering and cache policy per route. Preserve same-origin
  calls and separation of server-only and browser-only code.
- Keep SSR-only components unhydrated. Use the narrowest client directive that supports
  the interaction. Follow `svelte-project` for Svelte semantics and `aria-design-system`
  for UI and motion.
- Follow the root verification matrix and `apps/web/AGENTS.md`. Check affected rendering,
  data flow and island fallbacks. Use the module's mise tasks for executable checks.
