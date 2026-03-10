# typenix starter example
#
# Run `typenix` to see the type error.
# Open in VS Code with the typenix extension for full IDE support:
#   hover types, go-to-definition, autocomplete.

# Add `@ts:` to annotate the types of arguments
# @ts: {lib: Lib, stdenv: Stdenv, pkgs: Nixpkgs}
{ lib, stdenv, pkgs }:

let
  # ✅ Hover over `version` — go-to-definition on `concatStringsSep`
  #    jumps to nixpkgs.d.ts to see the Lib type
  version = lib.concatStringsSep "." (map toString [ 1 0 0 ]);

  # ✅ Hover to see: boolean
  isLinux = stdenv.hostPlatform.isLinux;

  # ✅ Hover to see: string
  greeting = lib.optionalString isLinux "Hello from Linux!";

  # ❌ Type error: Type 'number' is not assignable to type 'string'
  badVersion = lib.concatStringsSep "." [ 0 ];

in
stdenv.mkDerivation {
  pname = "example";
  inherit version;
  src = ./.;
  buildInputs = [ pkgs.hello ];
}
