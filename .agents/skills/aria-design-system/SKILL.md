---
name: aria-design-system
description: Use for HeyBlog UI and UX implementation or review, including layout, Tailwind CSS v4, themes, accessibility and motion. Skip changes with no UI effect.
---

# Aria Design System

## HeyBlog pages

HeyBlog helps readers find independent blogs and the people behind them. Let the
site names, authors' descriptions and links give the public pages their character.

- On the home page, give readers a blog to explore in the first view. In the directory,
  align names, descriptions and tags for scanning. Keep filters and the way back to
  results easy to find. On a detail page, distinguish the author's own site and feed
  from HeyBlog's checks and collection metadata.
- On About, tell the story of HeyBlog and 集博栈 through the two projects' milestones
  and original announcements. In the member directory, distinguish current members,
  alumni and contributors through the grouping of names. Link to governance details
  where readers need the distinction.
- For announcements and documentation, keep dates, headings and source links close
  to the passage they describe. Allow a narrower reading column than the directory.
- In the link graph, reserve room for the selected blog and its neighbors as filters
  open. Keep the selected path legible when the viewport changes.
- In workspaces, keep the active site or task, its status and relevant operations
  together. Make the scope of a change clear before confirmation, especially when
  approval publishes a site or revocation changes who can manage it.

## Visual hierarchy

- Give each view one focal point. Reserve solid primary color for its main action.
  Use tint for secondary emphasis and semantic colors for status.
- Group related content with spacing, alignment and fine borders. Keep resting cards flat.
  Reserve stronger shadows for overlays. Match the existing icon family and stroke weight.
- Cap ordinary corners at `rounded-md`. Reserve `rounded-full` for avatars, pill badges,
  status dots, switches, radios, progress tracks and step markers.
- Keep BlogsClub colors specific to its sign-in, binding and authorization controls.

## Tailwind CSS v4

Read `apps/web/src/styles/theme.css` for token values and breakpoints. Its `@theme inline`
aliases map semantic colors to the active theme. Use the same utility in both modes.
Define shared tokens there. Prefer existing utilities and custom property shorthand.
Avoid raw palette overrides, duplicate scales and `@apply`.

| Purpose | Theme token | Utility examples |
| --- | --- | --- |
| Page and panels | `--color-canvas`, `--color-surface`, `--color-subtle` | `bg-canvas`, `bg-surface`, `bg-subtle` |
| Body and captions | `--color-fg`, `--color-fg-muted` | `text-fg`, `text-fg-muted` |
| Boundaries and focus | `--color-line`, `--color-focus` | `border-line`, `outline-focus` |
| Main action | `--color-primary`, `--color-primary-fg` | `bg-primary text-primary-fg` |
| Action feedback | `--color-primary-hover`, `--color-primary-active` | `hover:bg-primary-hover active:bg-primary-active` |
| Secondary emphasis | `--color-tint`, `--color-tint-fg` | `bg-tint text-tint-fg` |
| Status | `--color-danger-bg`, `--color-danger-fg` | `bg-danger-bg text-danger-fg` |
| Type and corners | `--font-sans`, `--radius-md` | `font-sans`, `rounded-md` |
| Layout | `--breakpoint-sm` | `grid-cols-1 sm:grid-cols-2` |
| Timing | `--motion-color`, `--motion-base` | `duration-(--motion-color)`, `duration-(--motion-base)` |
| Easing | `--ease-standard`, `--ease-out` | `ease-standard`, `ease-out` |

- Pair status backgrounds and text the same way for `success`, `warning` and `info`.
  Use `text-fg-muted` for readable help. Reserve `text-fg-subtle` for placeholders,
  disabled content and decoration.
- Start with the narrow layout. Choose `xs:`, `sm:`, `md:`, `lg:`, `xl:` or `2xl:` when
  content needs more room. These breakpoints replace Tailwind defaults. Keep reading
  widths bounded and let extra space grow at the edges.

## Interaction and feedback

- For management lists, open details in a right-hand modal sheet, full width below `sm`.
  Keep the header and actions visible while the body scrolls. Edit and confirm in place.
  Use a centered dialog for creation and one-time results. Keep only one modal active.
- Confirm destructive actions and discarding unsaved changes. Preserve input on failure,
  associate errors with fields and prevent duplicate submissions while busy.
- Show what is loading, announce progress and hide decorative skeletons from assistive
  technology. Give empty states a next action and errors a safe recovery path.
- Announce routine toasts with `status` and urgent failures with `alert`. Pause dismissal
  on hover or focus and allow manual dismissal.

## Motion

- Anchor reveals to their trigger. Use `--motion-base` for controls and `--motion-fast`
  for quick exits. Toasts enter with `--motion-slow` and leave with `--motion-medium`.
  Keep exits quicker and lighter than entrances.
- Use `duration-(--motion-color)` for color feedback so theme changes remain immediate.
  Use `ease-standard` for reversible movement and `ease-out` for overlays.
- Transition only changed properties. Prefer interruptible opacity, translation and scale.
  Avoid `transition-all` and shadow interpolation. Reverse from the current visual state.
- Under `prefers-reduced-motion`, remove displacement, scaling, height animation and loops.
  Use `motion-reduce:transition-none` for immediate changes. Keep loading indicators visible
  and static. Limit overlay feedback to a short fade. Preserve focus and completion even
  when no transition event fires.

## Accessibility

- Keep the global `:focus-visible` outline. Name icon buttons and expose control states.
  Move focus into dialogs, contain it there and restore it to the trigger on close.
  Support Escape for dialogs and menus, and arrow keys plus Home/End for menus and tabs.
  Move the tab indicator immediately on keyboard navigation.
- Keep touch targets at least 44 × 44 px, or 40 × 40 px in compact desktop layouts from
  `sm` upward. Extend small controls' hit areas without overlap.
- Check both themes for contrast (4.5:1 for body text, 3:1 for large text and essential
  graphics). Verify the affected states at narrow and wide widths, with keyboard navigation
  and reduced motion.
