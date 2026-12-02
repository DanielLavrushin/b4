import assert from "node:assert/strict";
import { test } from "node:test";
import { isIpTarget } from "./catchall";
import { isSourceIp, splitSourceIpInput } from "./sourceIpInput";

const byteOrderMark = String.fromCharCode(0xfeff);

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

void test("a source range typed with spaces around the dash stays one entry", () => {
  assert.deepEqual(splitSourceIpInput("192.168.10.20 - 192.168.10.50"), ["192.168.10.20-192.168.10.50"]);
  assert.deepEqual(splitSourceIpInput("10.10.10.20 -10.10.10.50"), ["10.10.10.20-10.10.10.50"]);
  assert.deepEqual(splitSourceIpInput("10.10.10.20- 10.10.10.50"), ["10.10.10.20-10.10.10.50"]);
  assert.deepEqual(splitSourceIpInput("2001:db8::a - 2001:db8::f"), ["2001:db8::a-2001:db8::f"]);
  assert.deepEqual(splitSourceIpInput("10.0.0.1, 192.168.10.20 - 192.168.10.50 | 2001:db8::/64"), ["10.0.0.1", "192.168.10.20-192.168.10.50", "2001:db8::/64"]);
});

void test("source IP input rejects what the router's parser refuses", () => {
  for (const value of ["::ffff:01.2.3.4", "::ffff:0x1.2.3.4", "::ffff:1.2.3.04", "::ffff:01.2.3.0/120", "1.2.3.4-::ffff:01.2.3.9", `1.2.3.4${byteOrderMark}-1.2.3.9`, `${byteOrderMark}1.2.3.4`]) {
    assert.equal(isSourceIp(value), false, value);
  }
  for (const value of ["::1.2.3.4", "1:2:3:4:5:6:1.2.3.4", "::ffff:1.2.3.4", "0001::1"]) {
    assert.equal(isSourceIp(value), true, value);
  }
});

void test("a destination IP with a leading-zero or hex IPv4 tail is refused like the router refuses it", () => {
  for (const value of ["::ffff:01.2.3.4", "::ffff:0x1.2.3.4", "::ffff:01.2.3.0/120"]) {
    assert.equal(isIpTarget(value), false, value);
  }
  assert.equal(isIpTarget("::ffff:1.2.3.0/120"), true);
});
