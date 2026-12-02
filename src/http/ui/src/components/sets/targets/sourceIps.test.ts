import assert from "node:assert/strict";
import { test } from "node:test";
import { isSourceIp } from "./sourceIpInput";

void test("source IP input accepts addresses, CIDRs and inclusive ranges", () => {
  for (const value of ["192.168.88.0/24", "10.10.10.7", "10.10.10.20-10.10.10.50", "0.0.0.0/0", "::/0", "2001:db8::/64", "2001:db8::a-2001:db8::f", "::ffff:192.0.2.0/120", "192.0.2.1-192.0.2.1"]) {
    assert.equal(isSourceIp(value), true, value);
  }
});

void test("source IP input rejects invalid and cross-family ranges", () => {
  for (const value of ["", "host.example", "192.0.2.1/33", "2001:db8::/129", "::ffff:192.0.2.0/64", "192.0.2.2-192.0.2.1", "192.0.2.1-2001:db8::1", "1.1.1.1-2.2.2.2-3.3.3.3", "fe80::1%eth0", "1.2.3.4:443", "192.0.2.0/24-192.0.2.1"]) {
    assert.equal(isSourceIp(value), false, value);
  }
});
