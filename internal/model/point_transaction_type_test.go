package model

import "testing"

func TestPointTransactionTypeTagMatchesSSOT(t *testing.T) {
	assertSameSet(t, "PointTransaction.Type", checkTagValues(t, PointTransaction{}, "Type"), PointTransactionTypes)
}
