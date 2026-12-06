import { onUserUpdated, TOPIC } from "../src/consumers/userUpdated";

describe("users.updated.v1", () => {
  test("listens on the users topic", () => {
    expect(TOPIC).toBe("users.updated.v1");
  });

  test("caches the phone of the updated user", () => {
    expect(onUserUpdated({ id: "u-1", phone: "+4915112345678" })).toBe(
      "cache phone for u-1",
    );
  });
});
