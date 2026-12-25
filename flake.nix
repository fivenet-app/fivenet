# Based upon https://github.com/the-nix-way/dev-templates
{
  description = "Basic flake for FiveNet development";

  inputs = {
    nixpkgs.url = "github:nixos/nixpkgs?ref=release-26.05";
    nixpkgs-unstable.url = "github:nixos/nixpkgs?ref=nixos-unstable";
  };

  outputs =
    { self, nixpkgs, nixpkgs-unstable }:
    let
      goMajorVersion = 1;
      goMinorVersion = 27; # Change this to update the whole stack

      supportedSystems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forEachSupportedSystem =
        f:
        nixpkgs.lib.genAttrs supportedSystems (
          system:
          f {
            pkgs = import nixpkgs {
              inherit system;
              overlays = [ self.overlays.default ];
            };
            unstablePkgs = import nixpkgs-unstable { inherit system; };
          }
        );
    in
    {
      overlays.default = final: prev: {
        go = final."go_${toString goMajorVersion}_${toString goMinorVersion}";
      };

      devShells = forEachSupportedSystem (
        { pkgs, unstablePkgs }: {
          default = pkgs.mkShell {
            # Workaround CGO issue https://nixos.wiki/wiki/Go#Using_cgo_on_NixOS
            hardeningDisable = [ "fortify" ];

            packages = with pkgs; [
              # go + go Utilities
              go
              ## goimports, godoc, etc.
              gotools
              gofumpt
              ## https://github.com/golangci/golangci-lint
              unstablePkgs.golangci-lint
              ## Debugging
              delve

              # NodeJS
              nodejs_26
              pnpm_12

              # Protobuf
              buf
              protobuf
              protoc-gen-go
              protoc-gen-go-grpc

              # Utilities
              commitlint
              ripgrep
              sd
              shellcheck
              imagemagick
              natscli
            ];
          };
        }
      );
    };

}
