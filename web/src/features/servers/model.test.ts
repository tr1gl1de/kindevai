import { describe, expect, it } from "vitest";
import { enrolledWaiting } from "./api";
import { cpuPercent, filesystemPercent, keyFile, mainFilesystem, memoryPercent, shareOf } from "./model";

describe("server metrics read-outs", () => {
  it("keeps a missing source unknown instead of 0", () => {
    expect(cpuPercent(null)).toBeNull();
    expect(cpuPercent({ intervalSec: 10, ageSeconds: 0 })).toBeNull();
    expect(memoryPercent({ intervalSec: 10, ageSeconds: 0 })).toBeNull();
    expect(filesystemPercent(null)).toBeNull();
    expect(shareOf(5, 0)).toBeNull(); // a limit of 0 is "no limit"
    expect(shareOf(null, 10)).toBeNull();
  });

  it("computes used shares", () => {
    const m = { intervalSec: 10, ageSeconds: 0, memory: { totalBytes: 100, availableBytes: 25, swapTotalBytes: 0, swapUsedBytes: 0 } };
    expect(memoryPercent(m)).toBe(75);
    expect(shareOf(2, 8)).toBe(25);
  });

  it("sums a node's disk up by its root filesystem, else the largest", () => {
    const fs = (mount: string, totalBytes: number) => ({ mount, totalBytes, availableBytes: 0 });
    expect(mainFilesystem({ intervalSec: 1, ageSeconds: 0, filesystems: [fs("/data", 9), fs("/", 1)] })?.mount).toBe("/");
    expect(mainFilesystem({ intervalSec: 1, ageSeconds: 0, filesystems: [fs("/a", 1), fs("/b", 9)] })?.mount).toBe("/b");
  });

  it("names the host key file of a key type", () => {
    expect(keyFile("ssh-ed25519")).toBe("ed25519");
    expect(keyFile("ssh-rsa")).toBe("rsa");
    expect(keyFile("ecdsa-sha2-nistp256")).toBe("ecdsa");
  });
});

describe("waiting for the enrolled runner", () => {
  const tok = (state: "pending" | "used" | "revoked" | "expired", runnerId?: string) =>
    ({ id: "t", state, createdAt: "", expiresAt: "", ...(runnerId ? { runnerId } : {}) });
  it("waits while the token may still bring a runner, and not forever", () => {
    expect(enrolledWaiting(undefined, 0)).toBe(true);
    expect(enrolledWaiting(tok("used"), 3)).toBe(true);
    expect(enrolledWaiting(tok("used", "r9"), 3)).toBe(false);
    expect(enrolledWaiting(tok("revoked"), 3)).toBe(false);
    expect(enrolledWaiting(null, 3)).toBe(false);
    expect(enrolledWaiting(tok("pending"), 40)).toBe(false);
  });
});
