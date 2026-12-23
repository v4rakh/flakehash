{
  description = "flakehash recomputes stale fixed-output-derivation hashes in Nix files";

  inputs = {
    nixpkgs.url = "github:nixos/nixpkgs/nixos-unstable";
    flake-parts.url = "github:hercules-ci/flake-parts";
    versync = {
      url = "git+https://git.myservermanager.com/varakh/versync?ref=refs/tags/v0.2.0";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    inputs@{
      flake-parts,
      nixpkgs,
      self,
      ...
    }:
    flake-parts.lib.mkFlake { inherit inputs; } {
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];

      perSystem =
        { pkgs, inputs', ... }:
        {
          packages.default = pkgs.buildGoModule {
            pname = "flakehash";
            # Keep in sync with internal/meta.Version.
            version = "0.2.2";
            src = ./.;
            go = pkgs.go_1_26;
            ldflags = [
              "-s"
              "-w"
            ];
            # No third-party Go dependencies (stdlib only, no go.sum).
            vendorHash = null;
          };

          devShells.default = pkgs.mkShell {
            packages = with pkgs; [
              curl
              git-cliff
              gnumake
              go_1_26
              golangci-lint
              govulncheck
              grype
              jq
              openssh
              inputs'.versync.packages.default
            ];
          };
        };
    };
}
