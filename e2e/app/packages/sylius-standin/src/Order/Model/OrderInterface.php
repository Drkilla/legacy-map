<?php

namespace Sylius\Component\Order\Model;

use Doctrine\Common\Collections\Collection;

interface OrderInterface
{
    public function getId(): int;

    public function getTotal(): int;

    public function getItems(): Collection;

    public function getPaymentState(): string;

    public function setPaymentState(string $state): void;
}
