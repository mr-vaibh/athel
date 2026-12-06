"""How many points an order earns."""

POINTS_PER_EURO = 10
MAX_POINTS_PER_ORDER = 5000


def points_for(amount_cents: int) -> int:
    """Points for an order of amount_cents: 10 per whole euro, at most 5000.

    Refunds and empty orders earn none.
    """
    if amount_cents <= 0:
        return 0
    return min(amount_cents // 100 * POINTS_PER_EURO, MAX_POINTS_PER_ORDER)
