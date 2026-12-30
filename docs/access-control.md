# Access control

## Permissions and attributes

- Use `useAuth().can()` for service permissions; its computed result reacts to the current auth context. For a list of permissions, the default is `oneof`; pass `all` to require every permission.
- Use `attr()` or the typed attribute-list helpers for restrictions within a permission. Check the permission as well when an action requires both.
- Add `permission` to `definePageMeta` for protected routes, and use the same permission to control actions in the UI.
- Permission names and attributes originate in protobuf service options; use the generated permission types and existing definitions.

```ts
const { can, attr } = useAuth();
const canUpdate = can('qualifications.QualificationsService/UpdateQualification');
const canMakePublic = computed(() =>
    canUpdate.value && attr('qualifications.QualificationsService/UpdateQualification', 'Fields', 'Public').value,
);
```

## Resource access

- Service permission does not imply access to every resource. Use the resource's access helper and required access level for document, wiki, or other ACL-controlled actions.
- `checkAccess` in `app/utils/acl.ts` evaluates creator, user, job/grade, and qualification entries. Prefer resource wrappers such as `checkDocAccess` or `checkPageAccess` when they apply additional rules.
- Keep persisted permissions separate from proposed ACL edits. Warn separately if a valid change may remove the current user's access; let them cancel without losing edits.
- Frontend checks guide the UI; the backend must enforce service permissions, attribute restrictions, and resource access for every request. Never rely on a hidden button or route guard for authorization.
- Test allowed and denied cases, relevant grades and attributes, creator and superuser behavior, and changes to the active auth context.
