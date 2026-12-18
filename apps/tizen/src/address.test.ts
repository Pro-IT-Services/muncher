import assert from "node:assert/strict";
import { test } from "node:test";
import { addressesToTry, isExposed, isLocal } from "./address.ts";

test("home network addresses are local", () => {
  for (const a of ["192.168.1.20:8080", "10.0.2.2:8587", "172.16.0.5", "172.31.9.9", "127.0.0.1", "169.254.1.1", "100.64.0.1", "nas", "nas:8585", "nas.local", "muncher.home.arpa:80", "[::1]:8585", "[fd00::1]", "[fe80::1]:80"])
    assert.equal(isLocal(`http://${a}`), true, a);
});

test("internet addresses are not", () => {
  for (const a of ["muncher.example.com", "muncher.example.com:8585", "8.8.8.8", "172.15.0.1", "172.32.0.1", "192.169.1.1", "100.128.0.1", "[2001:db8::1]:80", "10.example.com", "local.example.com", "notlocal.com"])
    assert.equal(isLocal(`http://${a}`), false, a);
});

test("an internet address typed without a scheme is tried with HTTPS first", () => {
  assert.deepEqual(addressesToTry("muncher.example.com", "http://muncher.example.com"), ["https://muncher.example.com", "http://muncher.example.com"]);
  assert.deepEqual(addressesToTry("192.168.1.20:8080", "http://192.168.1.20:8080"), ["http://192.168.1.20:8080"]);
});

test("a typed scheme is kept", () => {
  assert.deepEqual(addressesToTry(" http://muncher.example.com", "http://muncher.example.com"), ["http://muncher.example.com"]);
  assert.deepEqual(addressesToTry("HTTPS://nas.local", "https://nas.local"), ["https://nas.local"]);
});

test("only plain HTTP over the internet is exposed", () => {
  assert.equal(isExposed("http://muncher.example.com"), true);
  assert.equal(isExposed("https://muncher.example.com"), false);
  assert.equal(isExposed("http://192.168.1.20:8080"), false);
});
