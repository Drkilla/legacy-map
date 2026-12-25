<?php

namespace App\Catalog;

final class PriceCalculator
{
    public function sumPrices(int $lines): int
    {
        $sum = 0;
        for ($i = 0; $i < $lines; ++$i) {
            $sum += $this->price(sprintf('SKU-%06d', $i), $i % 17 + 1)['amount'];
        }

        return $sum;
    }

    public function price(string $sku, int $quantity): array
    {
        return ['sku' => $sku, 'quantity' => $quantity, 'amount' => $this->applyTax($quantity * 990)];
    }

    private function applyTax(int $amount): int
    {
        return (int) round($amount * 1.2);
    }
}
