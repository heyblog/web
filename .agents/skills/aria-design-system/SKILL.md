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

## Responsive design targets

Use these targets when redesigning a layout. For existing pages, check the active
breakpoints in `apps/web/src/styles/theme.css` before using a named variant. The
current theme and the target scale differ. When migrating a breakpoint, update
the corresponding browser media queries and check both sides of the transition.

Start narrow. Use available CSS width for layout decisions and the component's
own width for columns. Pixel equivalents below assume a 16px base.

| Step | Target minimum | Layout when space permits |
| --- | --- | --- |
| Base | 0 | Single column, bottom sheet for filters, actions clear of safe areas |
| `xs` | 30rem (480px) | Place tools side by side and keep navigation collapsed |
| `sm` | 37.5rem (600px) | Use two columns if both cards fit and move filters into a side drawer |
| `md` | 52.5rem (840px) | Pair lists with details and group secondary actions in a menu |
| `lg` | 64rem (1024px) | Show desktop toolbars and inline directory filters |
| `xl` | 80rem (1280px) | Expand navigation and keep workspace menus open |
| `2xl` | 96rem (1536px) | Give dense workspaces more room while preserving reading width |

Keep drafts, filters, selections, focus and graph position through resizing,
split view, rotation and keyboard changes. On short screens, let content scroll
between a visible heading and actions. Keep controls clear of foldable hinges
when viewport segments are available.

### Content width and outer rails

Keep the page frame fluid. Limit the centered content row and align header and
footer interiors with it. Their backgrounds span the full frame.

- Deduct gutters once. Cap the row at 88rem and reading columns at 44rem.
  For equal gutters, use the larger horizontal safe-area inset with a minimum
  of 1rem, rising to 1.5rem at the target `sm` width.
- Use the frame's available width after scrollbar space for outer tools. At
  100rem, a 3rem strip can hold compact controls such as numbered steps. At
  116rem, allow full rails for filters, contents, summaries or contextual actions.
- Keep the row centered even with a single rail. Calculate each rail's width as
  `(frame width − 88rem) / 2 − 3rem`, clamped to 11–16rem. Leave a 1.5rem gap
  beside the row and at least 1.5rem beyond the rail. A 120rem frame fits
  13rem rails and a 126rem frame fits 16rem rails.
- Leave unused margins empty. When space runs out, move tools into the flow
  or an accessible panel. Keep a single instance of each editable control.

## Visual hierarchy

- Give each view one focal point. Reserve solid primary color for its main action.
  Keep counts, ordinary tags and decorative icons neutral. Use emerald for links, hover
  and active navigation, with a light tint for selections. Keep button fills separate from link text.
- Use the brand color for the entire home hero wordmark. Keep H and B at weight 800
  with a thin stroke and a short `--sem-wordmark-wash` brushstroke behind the lower
  quarter of each. Keep the other letters at weight 700 and expose one accessible heading.
- Use `bg-tint` for announcement banners and `text-tint-fg` for the speaker icon.
  Keep the hero announcement arrow and actions in the link color.
- On About, keep the seven numbered sections, icon cards and merging timelines.
  Use the full content row for grids and narrower measures for prose. Place the
  contents in the right outer rail only when the frame reaches 116rem.
  Retain brand-colored timeline dates and list markers and tinted avatar fallbacks.
- Pair status colors with text, icons or shapes. Use yellow-green for a successful review
  or healthy site, amber for warnings and red for failures or rejections.
- Group related content with spacing, alignment and fine borders. Keep resting cards flat.
  Reserve stronger shadows for overlays. Match the existing icon family and stroke weight.
- Align the home discovery heading and actions with the main content edges. Center
  the card grid independently. Use one to four columns in both discovery and the
  directory. Allow 20–22rem per card with 1rem gaps and shrink a single column on
  narrower screens. Show up to two rows of recommendations on the home page.
- In home project updates, place a tinted category before the title and keep the date
  aligned right. Show editors from 1024px. Below 600px, put category and date above
  the title. Omit empty descriptions and clamp longer ones to one line from 600px
  or two lines on smaller screens.
- List up to ten recently added blogs by approval date, newest first. From 840px,
  fill the left column top to bottom before the right, with the extra item on the
  left for odd totals. Use one column below 840px.
- Highlight the combined category and subcategory with `bg-tint text-tint-fg` in both card states.
  Keep ordinary tags, uncategorized labels and overflow counts neutral. Use the same link-colored
  border on hover, keyboard focus and expansion.
- Keep collapsed blog cards 12rem tall with statistics aligned along the bottom.
  Leave space when descriptions and tags are missing. Avoid filler text and nested panels.
- Omit labels that repeat a heading and instructions that restate a button.
  Explain consequences before a decision and give recovery steps where they help.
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
| Brand and verification | `--color-brand` | `text-brand` |
| Links | `--color-link`, `--color-link-hover` | `text-link hover:text-link-hover` |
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
- The project overrides Tailwind's default breakpoints.

## Interaction and feedback

- For management lists, open details in a right-hand modal sheet, full width below `sm`.
  Keep the header and actions visible while the body scrolls. Edit and confirm in place.
  Use a centered dialog for creation and one-time results. Keep only one modal active.
- Confirm destructive actions and discarding unsaved changes. Preserve input on failure,
  associate errors with fields and prevent duplicate submissions while busy.
- Show progress near the active control and hide decorative skeletons from assistive
  technology. Announce each outcome once. Keep persistent status beside the item.
  Give empty states a next action. If a refresh fails, retain the previous results
  and offer a retry where the failure occurred.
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
- Keep touch targets at least 44 × 44 px, including on hybrid devices. Allow
  40 × 40 px controls from `sm` upward only on fine-pointer devices without touch.
  Extend small controls' hit areas without overlap.
- Check both themes for contrast (4.5:1 for body text, 3:1 for large text and essential
  graphics). Verify the affected states at narrow and wide widths, with keyboard navigation
  and reduced motion.
