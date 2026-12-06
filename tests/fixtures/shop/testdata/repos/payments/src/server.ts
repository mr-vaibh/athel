// payments: charges orders. Reached only through the gateway at /payments/*.
import { createServer } from "node:http";
import { handle } from "./charge.ts";

createServer((req, res) => {
  const reply = handle(req.method ?? "", req.url ?? "");
  res.statusCode = reply.status;
  res.end(reply.body);
}).listen(8080);
