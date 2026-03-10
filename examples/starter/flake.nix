{
  description = "typenix starter — type-checked Nix with IDE support";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
    typenix.url = "git+file:../..";
    typenix.inputs.nixpkgs.follows = "nixpkgs";
  };

  outputs = { self, nixpkgs, typenix }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
    in
    {
      devShells = forAllSystems (system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.mkShell {
            packages = [
              typenix.packages.${system}.default
            ];
            shellHook = ''
              echo "typenix ready"
              echo ""
              echo "  typenix          # type-check all .nix files"
              echo ""
              echo "For IDE support, install the typenix VS Code extension."
              echo '  code --install-extension $(nix build github:ryanrasti/typenix#vscode-extension --print-out-paths)/typenix.vsix'
            '';
          };
        });
    };
}
