package redemptionclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

func (c *Client) AllowsStock(productID, connectionID uint) bool {
	return c != nil && connectionID == c.connectionID && c.products[productID]
}

// The inventory contains only issuer identifiers. Activation and disclosure use
// the paid child order as the idempotency key at the redemption service.
func (c *Client) DeliverStock(ctx context.Context, orderID uint, orderNo string, productID, skuID uint, ids []string) (string, error) {
	if !c.products[productID] || orderID < c.orderFloor || orderNo == "" || skuID == 0 || len(ids) < 1 || len(ids) > 100 {
		return "", errors.New("mapped delivery outside issuer scope")
	}
	body, err := json.Marshal(map[string]any{"order_id": orderID, "order_no": orderNo, "product_id": productID, "sku_id": skuID, "card_ids": ids})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/api/integration/stock-deliver", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return "", errors.New("stock issuer unavailable")
	}
	defer res.Body.Close()
	var reply struct {
		OK   bool
		Data deliveryResponse
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&reply) != nil || !reply.OK {
		return "", errors.New("stock issuer did not confirm delivery")
	}
	return reply.Data.customerPayload(len(ids), c.origin)
}
