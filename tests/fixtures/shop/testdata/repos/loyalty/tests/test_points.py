from loyalty.points import MAX_POINTS_PER_ORDER, points_for


def test_ten_points_per_whole_euro() -> None:
    assert points_for(1299) == 120


def test_refunds_and_empty_orders_earn_nothing() -> None:
    assert points_for(0) == 0
    assert points_for(-500) == 0


def test_points_are_capped() -> None:
    assert points_for(10_000_000) == MAX_POINTS_PER_ORDER
