# Data fetching and mutations

## Fetching

- Use `useAuthedLazyAsyncData` for auth-dependent data. Choose the narrowest appropriate scope from `useAuth().keys` and use a stable, resource-specific key; include changing identifiers in that key.
- Pass its abort signal to the gRPC request. Render loading, error, empty, and success states, and offer retry where appropriate.
- Auth-scoped keys change with the relevant identity or capability context and prevent reuse across contexts.

```ts
const { data, status, error, refresh } = useAuthedLazyAsyncData(
    'capabilities',
    'settings-centrum-settings',
    async ({ signal }) => {
        const { response } = await client.getSettings({}, { abort: signal });
        return response.settings;
    },
);
```

## Auth key scopes

Choose a scope that includes every part of the auth context that can change the response. The scopes are defined in [`useAuth.ts` (`const authKeys`)](../app/composables/useAuth.ts):

- `account`: account ID, for data shared across the account's characters.
- `character`: account and character IDs, for character-specific data.
- `capabilities`: account and character IDs plus superuser and admin capability flags, for data affected by those capabilities.
- `userState`: all `capabilities` fields plus job and grade, for data affected by the active character's job or grade.

Every scope also includes the auth-context revision. `useAuthedLazyAsyncData` combines the selected scope with the resource key and pauses queries while the auth context is transitioning. See [`useAuthedLazyAsyncData.ts`](../app/composables/useAuthedLazyAsyncData.ts) for the implementation.

## Mutations and errors

- Guard form submissions with `useSubmitGuard`; show pending state and retain edits on failure. See [form design](form-design.md).
- Handle gRPC errors consistently with `handleGRPCError`. Rethrow when the caller must know the operation failed; do not report success or reset unsaved changes on failure.
- After a successful mutation, update local data from the response or refresh the affected query. Avoid overwriting unrelated pending edits.
- Test loading, success, failure, retry, and auth-context changes where relevant.
