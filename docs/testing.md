# Testing

- Put frontend unit tests next to their source as `*.test.ts` or `*.spec.ts`; Nuxt integration tests live under `app/test/nuxt/`. See `vitest.config.ts` for project configuration.
- Test observable behavior and meaningful boundaries: validation, permissions and ACLs, loading and error states, saves, and unsaved changes.
- Mock gRPC or auth at the boundary when needed. Include denied permissions and failed requests, not only successful paths.
- Add Go tests alongside affected backend packages; test authorization on the server independently of frontend visibility.

```sh
pnpm test                                      # frontend suite
pnpm exec vitest run app/composables/useAuth.test.ts
make tests-go                                  # Go suite
```

- Run the checks relevant to the change; document any checks that could not be run.
