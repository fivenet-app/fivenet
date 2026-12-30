# Modals, drawers, and navigation

- Use `useOverlay().create()` for programmatically opened overlays and await their result when the caller needs a decision.
- Define clear close events and results. A cancelled confirmation must leave the underlying state unchanged.
- For forms in a modal or drawer, use `useSnapshotChanges` and call `confirmLeave` before closing with unsaved edits. Disable closing while a save is in progress when appropriate.

```ts
async function closeModal(): Promise<void> {
    if (!canSubmit.value) return;
    if (hasUnsavedChanges.value && !(await confirmLeave())) return;
    emit('close', false);
}
```

- Use route query state for tabs when the selected tab should survive navigation or be linkable; preserve unrelated query parameters when changing it.
- Validation navigation should reveal and focus the first invalid field on submission, without changing tabs while the user edits. See [form design](form-design.md).
- Reuse the existing confirmation components for potentially destructive actions and access-loss warnings; distinguish warnings from validation errors.
