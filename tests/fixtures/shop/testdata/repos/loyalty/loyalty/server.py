"""GET /v1/points?amount=<cents> answers the points an order of that amount earns."""

import json
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import parse_qs, urlparse

from loyalty.points import points_for


class Handler(BaseHTTPRequestHandler):
    def do_GET(self) -> None:
        url = urlparse(self.path)
        amount = parse_qs(url.query).get("amount", [""])[0]
        if url.path != "/v1/points" or not amount.lstrip("-").isdigit():
            self.send_response(404)
            self.end_headers()
            return
        body = json.dumps({"points": points_for(int(amount))}).encode()
        self.send_response(200)
        self.end_headers()
        self.wfile.write(body)


def main() -> None:
    HTTPServer(("", 8080), Handler).serve_forever()


if __name__ == "__main__":
    main()
