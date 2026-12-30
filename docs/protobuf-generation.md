# Protobuf and generated code

- Define and change protobuf messages, services, and service permission options in `proto/`.
- Generated Go and TypeScript APIs live under `gen/go/proto/` and `gen/ts/`. Change their source definitions and regenerate rather than hand-editing generated files.
- Service permission and attribute options in `proto/codegen/perms/` feed generated permission definitions; inspect existing service options when adding or changing permissions.
- Format and regenerate after a protobuf change, then review the resulting source and generated diff. The commands require the project's configured generation tools.

```sh
make fmt-proto
make gen-proto
```

- `make gen` also regenerates SQL and requires the development database. Run the relevant frontend and Go checks for the affected APIs.
