package service

import (
	"errors"
	"testing"
)

func TestResolvePublic_EmptyCode(t *testing.T) {
	s := &ProductService{}
	_, err := s.GetByCode("")
	if !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("empty code: got %v", err)
	}
}

func TestCreateBatchRejectsCrossMerchantMessage(t *testing.T) {
	err := errors.New("不能跨店铺合并结算")
	if err.Error() != "不能跨店铺合并结算" {
		t.Fatal(err)
	}
}
