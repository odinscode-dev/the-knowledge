import { describe, expect, it } from "vitest";
import type { Department } from "./api";
import { departmentNamed } from "./departmentNamed";

function dept(id: string, name: string, systemSlug = ""): Department {
  return {
    id,
    name,
    description: "",
    system_slug: systemSlug,
    status: "approved",
    document_count: 0,
    group_count: 0,
    created_at: "",
    updated_at: "",
  };
}

const DEPARTMENTS = [dept("1", "Carbide UI"), dept("2", "Public", "public"), dept("3", "Growdog")];
const label = (d: Department) => (d.system_slug === "public" ? "Öffentlich" : d.name);

describe("departmentNamed", () => {
  it("finds a department by its exact name, ignoring case and outer space", () => {
    expect(departmentNamed("  carbide ui ", DEPARTMENTS, label)?.id).toBe("1");
  });

  it("finds a reserved department by its translated label", () => {
    expect(departmentNamed("öffentlich", DEPARTMENTS, label)?.id).toBe("2");
  });

  it("does not match a term that only resembles a department", () => {
    expect(departmentNamed("Carbide", DEPARTMENTS, label)).toBeNull();
    expect(departmentNamed("Carbide UI Tokens", DEPARTMENTS, label)).toBeNull();
  });

  it("does not match an empty term", () => {
    expect(departmentNamed("   ", DEPARTMENTS, label)).toBeNull();
  });
});
