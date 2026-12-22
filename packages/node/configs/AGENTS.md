# Shared Node tooling

- Treat `package.json` exports and typed factory options as workspace contracts.
  Update consumers together. Extend existing factories before adding entry points.
- Share settings used by at least two consumers. Keep Prettier plugin-free and ESLint
  framework-neutral. Consumers compose their parsers, plugins, framework configuration
  and bare file extensions.
- Declare dependencies imported by shared configurations in the root manifest.
  Locally imported plugins and parsers belong to their consuming module.
- `:verify` and `:check` both run formatting, lint and type checks. Changes to shared rules
  or exports require root `mise run verify`. Keep quality gates intact.
