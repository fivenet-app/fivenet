# Localization and notifications

- Put user-facing text in the locale files under `i18n/locales/`; update both English and German entries. Reuse existing keys where the meaning matches.
- Use `$t()` in templates and `useI18n().t()` in scripts. Pass counts for pluralized strings and named parameters for interpolated values.
- Localize validation messages, accessible labels, confirmation text, and empty/error states as well as visible headings.
- Use `useNotificationsStore()` and existing notification keys and types for action feedback. Report success only after the operation succeeds; use the shared gRPC error handler for request failures.

```ts
notifications.add({
    title: { key: 'notifications.action_successful.title', parameters: {} },
    description: { key: 'notifications.action_successful.content', parameters: {} },
    type: NotificationType.SUCCESS,
});
```
