<?php

namespace App\Entity;

final class OrderItem
{
    public function __construct(
        private int $id,
        private string $sku,
        private int $unitPrice,
        private int $quantity,
    ) {
    }

    public function getId(): int
    {
        return $this->id;
    }

    public function getSku(): string
    {
        return $this->sku;
    }

    public function getSubtotal(): int
    {
        return $this->unitPrice * $this->quantity;
    }
}
