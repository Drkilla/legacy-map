<?php

namespace App\Entity;

use Doctrine\Common\Collections\ArrayCollection;
use Doctrine\Common\Collections\Collection;
use Sylius\Component\Order\Model\OrderInterface;

final class Order implements OrderInterface
{
    private Collection $items;
    private string $paymentState = 'new';
    private int $loyaltyPoints = 0;

    public function __construct(private int $id, private string $customerBadge)
    {
        $this->items = new ArrayCollection();
    }

    public function getId(): int
    {
        return $this->id;
    }

    public function getCustomerBadge(): string
    {
        return $this->customerBadge;
    }

    public function addItem(OrderItem $item): void
    {
        $this->items->set($item->getId(), $item);
    }

    public function removeItem(int $itemId): void
    {
        $this->items->remove($itemId);
    }

    public function getItems(): Collection
    {
        return $this->items;
    }

    public function getTotal(): int
    {
        $total = 0;
        foreach ($this->items as $item) {
            $total += $item->getSubtotal();
        }

        return $total;
    }

    public function getPaymentState(): string
    {
        return $this->paymentState;
    }

    public function setPaymentState(string $state): void
    {
        $this->paymentState = $state;
    }

    public function getLoyaltyPoints(): int
    {
        return $this->loyaltyPoints;
    }

    public function setLoyaltyPoints(int $points): void
    {
        $this->loyaltyPoints = $points;
    }
}
