// payments: charges orders. Reached only through the gateway at /payments/*.
export interface Reply {
  status: number;
  body: string;
}

export function handle(method: string, url: string): Reply {
  if (method === "POST" && url === "/charge") {
    return { status: 200, body: JSON.stringify({ status: "charged" }) };
  }
  return { status: 404, body: "" };
}
