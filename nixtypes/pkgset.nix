{ lib, stdenv }:
{
  hello = stdenv.mkDerivation { pname = "hello"; version = "1.0"; };
  goodbye = stdenv.mkDerivation { pname = "goodbye"; version = "2.0"; };
}
